package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	ExitOK       = 0
	ExitGeneral  = 1
	ExitUsage    = 2
	ExitAuth     = 3
	ExitNotFound = 4
	ExitServer   = 5
	ExitPartial  = 6
)

type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	switch {
	case e.Code != "" && e.Message != "":
		return e.Code + ": " + e.Message
	case e.Message != "":
		return e.Message
	case e.Code != "":
		return e.Code
	default:
		return fmt.Sprintf("HTTP %d", e.StatusCode)
	}
}

func (e *APIError) ExitCode() int {
	switch e.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ExitAuth
	case http.StatusNotFound:
		return ExitNotFound
	case http.StatusBadRequest:
		return ExitUsage
	case http.StatusUnprocessableEntity:
		if e.Code == "SIGNING_FAILED" {
			return ExitGeneral
		}
		return ExitUsage
	default:
		if e.StatusCode >= 500 || e.StatusCode == 0 {
			return ExitServer
		}
		return ExitGeneral
	}
}

type Client struct {
	BaseURL, UploadURL, Token, UserAgent string
	HTTP, UploadHTTP                     *http.Client
}

func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: NormalizeServerURL(baseURL), Token: strings.TrimSpace(token), UserAgent: "fenfa-cli",
		HTTP: &http.Client{Timeout: 30 * time.Second}, UploadHTTP: &http.Client{Timeout: 0},
	}
}

func (c *Client) setHeaders(req *http.Request, contentType string) {
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Token != "" {
		req.Header.Set("X-Auth-Token", c.Token)
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body, out any) error {
	if c.BaseURL == "" {
		return &APIError{StatusCode: http.StatusUnauthorized, Code: "NO_SERVER", Message: "server URL not configured"}
	}
	endpoint := c.BaseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var reqBody io.Reader
	ct := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		reqBody, ct = bytes.NewReader(b), "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reqBody)
	if err != nil {
		return err
	}
	c.setHeaders(req, ct)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return &APIError{StatusCode: 0, Code: "NETWORK_ERROR", Message: err.Error()}
	}
	defer resp.Body.Close()
	return decodeEnvelope(resp, out)
}

func doReq[T any](c *Client, ctx context.Context, method, path string, q url.Values, body any) (*T, error) {
	var out T
	return &out, c.doJSON(ctx, method, path, q, body, &out)
}

func buildQuery(pairs ...string) url.Values {
	q := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			q.Set(pairs[i], pairs[i+1])
		}
	}
	return q
}

func intStr(n int) string {
	if n > 0 {
		return strconv.Itoa(n)
	}
	return ""
}

func decodeEnvelope(resp *http.Response, out any) error {
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return &APIError{StatusCode: resp.StatusCode, Code: "READ_ERROR", Message: err.Error()}
	}
	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		if resp.StatusCode >= 400 {
			return &APIError{StatusCode: resp.StatusCode, Code: "HTTP_ERROR", Message: strings.TrimSpace(string(raw))}
		}
		return fmt.Errorf("decode server response: %w", err)
	}
	if !env.OK || resp.StatusCode >= 400 {
		code, msg := "API_ERROR", http.StatusText(resp.StatusCode)
		if env.Error != nil {
			if env.Error.Code != "" {
				code = env.Error.Code
			}
			if env.Error.Message != "" {
				msg = env.Error.Message
			}
		}
		return &APIError{StatusCode: resp.StatusCode, Code: code, Message: msg}
	}
	if out != nil && len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("decode response data: %w", err)
		}
	}
	return nil
}

type productWrap struct {
	Product ProductSummary `json:"product"`
}
type variantWrap struct {
	Variant Variant `json:"variant"`
}
type releaseWrap struct {
	Release Release `json:"release"`
}

func (c *Client) Health(ctx context.Context) (*HealthData, error) {
	return doReq[HealthData](c, ctx, http.MethodGet, "/healthz", nil, nil)
}
func (c *Client) WhoAmI(ctx context.Context) (*WhoAmIData, error) {
	return doReq[WhoAmIData](c, ctx, http.MethodGet, "/api/whoami", nil, nil)
}
func (c *Client) UploadConfig(ctx context.Context) (*UploadConfigData, error) {
	return doReq[UploadConfigData](c, ctx, http.MethodGet, "/admin/api/upload-config", nil, nil)
}

type ListProductsOptions struct {
	Query, Published string
	Limit, Offset    int
}

func (c *Client) ListProducts(ctx context.Context, o ListProductsOptions) (*ProductListData, error) {
	pub := o.Published
	if pub == "all" {
		pub = ""
	}
	return doReq[ProductListData](c, ctx, http.MethodGet, "/admin/api/products", buildQuery("q", o.Query, "published", pub, "limit", intStr(o.Limit), "offset", intStr(o.Offset)), nil)
}
func (c *Client) GetProduct(ctx context.Context, idOrSlug string) (*ProductDetail, error) {
	return doReq[ProductDetail](c, ctx, http.MethodGet, "/admin/api/products/"+url.PathEscape(idOrSlug), nil, nil)
}
func (c *Client) CreateProduct(ctx context.Context, in ProductCreateInput) (*ProductSummary, error) {
	w, err := doReq[productWrap](c, ctx, http.MethodPost, "/admin/api/products", nil, in)
	return &w.Product, err
}
func (c *Client) UpdateProduct(ctx context.Context, idOrSlug string, in ProductUpdateInput) (*ProductSummary, error) {
	w, err := doReq[productWrap](c, ctx, http.MethodPut, "/admin/api/products/"+url.PathEscape(idOrSlug), nil, in)
	return &w.Product, err
}
func (c *Client) DeleteProduct(ctx context.Context, idOrSlug string) error {
	return c.doJSON(ctx, http.MethodDelete, "/admin/api/products/"+url.PathEscape(idOrSlug), nil, nil, nil)
}
func (c *Client) ListVariants(ctx context.Context) ([]Variant, error) {
	var w struct {
		Items []Variant `json:"items"`
	}
	return w.Items, c.doJSON(ctx, http.MethodGet, "/admin/api/variants", nil, nil, &w)
}
func (c *Client) CreateVariant(ctx context.Context, productIDOrSlug string, in VariantInput) (*Variant, error) {
	w, err := doReq[variantWrap](c, ctx, http.MethodPost, "/admin/api/products/"+url.PathEscape(productIDOrSlug)+"/variants", nil, in)
	return &w.Variant, err
}
func (c *Client) UpdateVariant(ctx context.Context, variantID string, in VariantInput) (*Variant, error) {
	w, err := doReq[variantWrap](c, ctx, http.MethodPut, "/admin/api/variants/"+url.PathEscape(variantID), nil, in)
	return &w.Variant, err
}
func (c *Client) DeleteVariant(ctx context.Context, variantID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/admin/api/variants/"+url.PathEscape(variantID), nil, nil, nil)
}
func (c *Client) GetVariantStats(ctx context.Context, variantID string) (*VariantStatsData, error) {
	return doReq[VariantStatsData](c, ctx, http.MethodGet, "/admin/api/variants/"+url.PathEscape(variantID)+"/stats", nil, nil)
}
func (c *Client) UpdateRelease(ctx context.Context, releaseID string, in ReleaseUpdateInput) (*Release, error) {
	w, err := doReq[releaseWrap](c, ctx, http.MethodPut, "/admin/api/releases/"+url.PathEscape(releaseID), nil, in)
	return &w.Release, err
}
func (c *Client) DeleteRelease(ctx context.Context, releaseID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/admin/api/releases/"+url.PathEscape(releaseID), nil, nil, nil)
}
func (c *Client) ParseApp(ctx context.Context, filePath string) (map[string]any, error) {
	base, err := c.uploadBase(ctx)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	return result, c.doMultipart(ctx, base+"/admin/api/parse-app", "app_file", filePath, nil, nil, &result)
}

func (c *Client) Upload(ctx context.Context, req UploadRequest) (*UploadResult, error) {
	fields := map[string]string{"variant_id": req.VariantID}
	for k, v := range map[string]string{"version": req.Version, "channel": req.Channel, "min_os": req.MinOS, "changelog": req.Changelog} {
		if v != "" {
			fields[k] = v
		}
	}
	if req.Build > 0 {
		fields["build"] = strconv.FormatInt(req.Build, 10)
	}
	path := "/upload"
	if req.Smart {
		path = "/smart-upload"
	}
	base, err := c.uploadBase(ctx)
	if err != nil {
		return nil, err
	}
	var result UploadResult
	return &result, c.doMultipart(ctx, base+path, "app_file", req.FilePath, fields, req.OnProgress, &result)
}

// uploadBase picks where file uploads go: the explicit upload URL, else the
// upload domain set in the server's settings, else the server itself.
func (c *Client) uploadBase(ctx context.Context) (string, error) {
	if c.UploadURL != "" || c.BaseURL == "" {
		return NormalizeServerURL(c.UploadURL), nil
	}
	cfg, err := c.UploadConfig(ctx)
	if err != nil {
		return "", err
	}
	if d := NormalizeServerURL(cfg.UploadDomain); d != "" {
		return d, nil
	}
	return c.BaseURL, nil
}

func (c *Client) doMultipart(ctx context.Context, endpoint, fileField, filePath string, fields map[string]string, onProgress func(sent, total int64), out any) error {
	if c.BaseURL == "" && c.UploadURL == "" {
		return &APIError{StatusCode: http.StatusUnauthorized, Code: "NO_SERVER", Message: "server URL not configured"}
	}
	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("open file %s: %w", filePath, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat file %s: %w", filePath, err)
	}

	pr, pw := io.Pipe()
	defer pr.Close()
	bw := bufio.NewWriterSize(pw, 256<<10)
	mw := multipart.NewWriter(bw)
	go func() {
		defer pw.Close()
		write := func() error {
			for k, v := range fields {
				if err := mw.WriteField(k, v); err != nil {
					return err
				}
			}
			part, err := mw.CreateFormFile(fileField, filepath.Base(filePath))
			if err != nil {
				return err
			}
			var dst io.Writer = part
			if onProgress != nil {
				dst = &progressWriter{w: part, total: st.Size(), cb: onProgress}
			}
			if _, err := io.Copy(dst, f); err != nil {
				return err
			}
			if err := mw.Close(); err != nil {
				return err
			}
			return bw.Flush()
		}
		if err := write(); err != nil {
			_ = pw.CloseWithError(err)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, pr)
	if err != nil {
		return err
	}
	c.setHeaders(req, mw.FormDataContentType())
	hc := c.UploadHTTP
	if hc == nil {
		hc = c.HTTP
	}
	resp, err := hc.Do(req)
	if err != nil {
		return &APIError{StatusCode: 0, Code: "NETWORK_ERROR", Message: err.Error()}
	}
	defer resp.Body.Close()
	return decodeEnvelope(resp, out)
}

type progressWriter struct {
	w           io.Writer
	sent, total int64
	cb          func(sent, total int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 {
		p.sent += int64(n)
		p.cb(p.sent, p.total)
	}
	return n, err
}

type ListDevicesOptions struct {
	VariantID, AppID, Query, From, To string
	Limit, Offset                     int
}

func (c *Client) ListDevices(ctx context.Context, o ListDevicesOptions) (*IOSDeviceListData, error) {
	return doReq[IOSDeviceListData](c, ctx, http.MethodGet, "/admin/api/ios_devices",
		buildQuery("variant_id", o.VariantID, "app_id", o.AppID, "q", o.Query, "from", o.From, "to", o.To, "limit", intStr(o.Limit), "offset", intStr(o.Offset)), nil)
}
func (c *Client) RegisterDevice(ctx context.Context, deviceID string) (map[string]any, error) {
	var data map[string]any
	return data, c.doJSON(ctx, http.MethodPost, "/admin/api/devices/"+url.PathEscape(deviceID)+"/register-apple", nil, nil, &data)
}
func (c *Client) BatchRegisterDevices(ctx context.Context, deviceIDs []string) (*BatchRegisterResult, error) {
	return doReq[BatchRegisterResult](c, ctx, http.MethodPost, "/admin/api/devices/register-apple", nil, map[string]any{"device_ids": deviceIDs})
}
func (c *Client) AppleStatus(ctx context.Context) (*AppleStatusData, error) {
	return doReq[AppleStatusData](c, ctx, http.MethodGet, "/admin/api/apple/status", nil, nil)
}
func (c *Client) AppleListDevices(ctx context.Context) ([]map[string]any, error) {
	var data []map[string]any
	return data, c.doJSON(ctx, http.MethodGet, "/admin/api/apple/devices", nil, nil, &data)
}

type ListEventsOptions struct {
	Type, AppID, VariantID, ReleaseID, From, To string
	Limit, Offset                               int
}

func (c *Client) ListEvents(ctx context.Context, o ListEventsOptions) (*EventListData, error) {
	return doReq[EventListData](c, ctx, http.MethodGet, "/admin/api/events",
		buildQuery("type", o.Type, "app_id", o.AppID, "variant_id", o.VariantID, "release_id", o.ReleaseID, "from", o.From, "to", o.To, "limit", intStr(o.Limit), "offset", intStr(o.Offset)), nil)
}

func (c *Client) ExportCSV(ctx context.Context, kind string, params url.Values, w io.Writer) error {
	if c.BaseURL == "" {
		return &APIError{StatusCode: http.StatusUnauthorized, Code: "NO_SERVER", Message: "server URL not configured"}
	}
	path, ok := map[string]string{"releases": "/admin/exports/releases.csv", "events": "/admin/exports/events.csv", "devices": "/admin/exports/ios_devices.csv", "ios_devices": "/admin/exports/ios_devices.csv"}[kind]
	if !ok {
		return &APIError{StatusCode: http.StatusBadRequest, Code: "INVALID_EXPORT", Message: "export kind must be releases, events, or devices"}
	}
	endpoint := c.BaseURL + path
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	c.setHeaders(req, "")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return &APIError{StatusCode: 0, Code: "NETWORK_ERROR", Message: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return decodeEnvelope(resp, nil)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

func (c *Client) ListTokens(ctx context.Context) ([]AccessToken, error) {
	var w struct {
		Items []AccessToken `json:"items"`
	}
	return w.Items, c.doJSON(ctx, http.MethodGet, "/admin/api/tokens", nil, nil, &w)
}
func (c *Client) CreateToken(ctx context.Context, in AccessTokenInput) (*AccessToken, error) {
	w, err := doReq[struct {
		Token AccessToken `json:"token"`
	}](c, ctx, http.MethodPost, "/admin/api/tokens", nil, in)
	if err != nil {
		return nil, err
	}
	return &w.Token, nil
}
func (c *Client) UpdateToken(ctx context.Context, id string, in AccessTokenInput) (*AccessToken, error) {
	w, err := doReq[struct {
		Token AccessToken `json:"token"`
	}](c, ctx, http.MethodPut, "/admin/api/tokens/"+url.PathEscape(id), nil, in)
	if err != nil {
		return nil, err
	}
	return &w.Token, nil
}
func (c *Client) RotateToken(ctx context.Context, id string) (*AccessToken, error) {
	w, err := doReq[struct {
		Token AccessToken `json:"token"`
	}](c, ctx, http.MethodPost, "/admin/api/tokens/"+url.PathEscape(id)+"/rotate", nil, nil)
	if err != nil {
		return nil, err
	}
	return &w.Token, nil
}
func (c *Client) DeleteToken(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/admin/api/tokens/"+url.PathEscape(id), nil, nil, nil)
}

func (c *Client) GetSettings(ctx context.Context) (*SystemSettings, error) {
	return doReq[SystemSettings](c, ctx, http.MethodGet, "/admin/api/settings", nil, nil)
}
func (c *Client) UpdateSettings(ctx context.Context, in SystemSettingsUpdate) (*SystemSettings, error) {
	return doReq[SystemSettings](c, ctx, http.MethodPut, "/admin/api/settings", nil, in)
}
