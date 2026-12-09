package apple

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	baseURL     = "https://api.appstoreconnect.apple.com/v1"
	tokenExpiry = 20 * time.Minute
)

type Client struct {
	baseURL                 string
	keyID, issuerID, teamID string
	privateKey              *ecdsa.PrivateKey
	httpClient              *http.Client
	mu                      sync.Mutex
	cachedJWT               string
	jwtExp                  time.Time
}

type Device struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes struct {
		Name        string `json:"name"`
		UDID        string `json:"udid"`
		Platform    string `json:"platform"`
		Status      string `json:"status"`
		DeviceClass string `json:"deviceClass"`
		Model       string `json:"model"`
		AddedDate   string `json:"addedDate"`
	} `json:"attributes"`
}
type DevicesResponse struct {
	Data  []Device `json:"data"`
	Links struct {
		Self string `json:"self"`
		Next string `json:"next"`
	} `json:"links"`
}
type DeviceResponse struct {
	Data Device `json:"data"`
}
type ErrorResponse struct {
	Errors []struct {
		ID, Status, Code, Title, Detail string
	} `json:"errors"`
}

func (e *ErrorResponse) Error() string {
	if len(e.Errors) == 0 {
		return "unknown error"
	}
	return e.Errors[0].Code + ": " + e.Errors[0].Detail
}

func NewClient(keyID, issuerID, privateKeyPEM, teamID string) (*Client, error) {
	if keyID == "" || issuerID == "" || privateKeyPEM == "" {
		return nil, errors.New("missing required credentials")
	}
	block, _ := pem.Decode([]byte(privateKeyPEM))
	if block == nil {
		return nil, errors.New("failed to decode PEM block")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse private key: %w", err)
	}
	ecdsaKey, ok := key.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("key is not an ECDSA private key")
	}
	return &Client{baseURL: baseURL, keyID: keyID, issuerID: issuerID, privateKey: ecdsaKey, teamID: teamID, httpClient: &http.Client{Timeout: 30 * time.Second}}, nil
}

func (c *Client) generateJWT() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.cachedJWT != "" && now.Add(2*time.Minute).Before(c.jwtExp) {
		return c.cachedJWT, nil
	}
	exp := now.Add(tokenExpiry)
	hdr, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": c.keyID, "typ": "JWT"})
	pay, _ := json.Marshal(map[string]any{"iss": c.issuerID, "iat": now.Unix(), "exp": exp.Unix(), "aud": "appstoreconnect-v1"})
	input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(pay)
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, c.privateKey, sum[:])
	if err != nil {
		return "", fmt.Errorf("failed to sign JWT: %w", err)
	}
	n := (c.privateKey.Curve.Params().BitSize + 7) / 8
	sig, rb, sb := make([]byte, 2*n), r.Bytes(), s.Bytes()
	copy(sig[n-len(rb):n], rb)
	copy(sig[2*n-len(sb):], sb)
	c.cachedJWT, c.jwtExp = input+"."+base64.RawURLEncoding.EncodeToString(sig), exp
	return c.cachedJWT, nil
}

func (c *Client) doRequest(method, path string, body, out any) error {
	token, err := c.generateJWT()
	if err != nil {
		return err
	}
	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("failed to marshal request body: %w", err)
		}
		reqBody = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.baseURL+path, reqBody)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode >= 400 {
		var errResp ErrorResponse
		if json.Unmarshal(respBody, &errResp) == nil && len(errResp.Errors) > 0 {
			return &errResp
		}
		return fmt.Errorf("API error: %s (status %d)", string(respBody), resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(respBody, out)
	}
	return nil
}

func (c *Client) TestConnection() error {
	return c.doRequest(http.MethodGet, "/devices?limit=1", nil, nil)
}

func (c *Client) ListDevices() ([]Device, error) {
	return getAll[Device](c, "/devices?limit=200")
}

// getAll follows links.next until every page of a list endpoint is read.
func getAll[T any](c *Client, path string) ([]T, error) {
	var all []T
	for path != "" {
		var resp struct {
			Data  []T `json:"data"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		if err := c.doRequest(http.MethodGet, path, nil, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Data...)
		path = strings.TrimPrefix(resp.Links.Next, c.baseURL)
	}
	return all, nil
}

func DefaultDeviceName(udid string) string {
	if len(udid) > 8 {
		return "Device " + udid[:8]
	}
	return "Device " + udid
}

func (c *Client) RegisterDevice(udid, name string) (*Device, error) {
	if udid == "" {
		return nil, errors.New("UDID is required")
	}
	if name == "" {
		name = DefaultDeviceName(udid)
	}
	var resp DeviceResponse
	err := c.doRequest(http.MethodPost, "/devices", map[string]any{
		"data": map[string]any{"type": "devices", "attributes": map[string]string{"name": name, "udid": udid, "platform": "IOS"}},
	}, &resp)
	if err != nil {
		return nil, err
	}
	return &resp.Data, nil
}

func (c *Client) FindDeviceByUDID(udid string) (*Device, error) {
	var resp DevicesResponse
	if err := c.doRequest(http.MethodGet, "/devices?filter[udid]="+url.QueryEscape(udid), nil, &resp); err != nil {
		return nil, err
	}
	if len(resp.Data) == 0 {
		return nil, nil
	}
	return &resp.Data[0], nil
}
