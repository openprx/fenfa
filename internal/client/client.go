package client

import (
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

// Exit codes aligned for deterministic Agent error handling.
const (
	ExitOK      = 0
	ExitGeneral = 1
	ExitUsage   = 2
	ExitAuth    = 3
	ExitNotFound = 4
	ExitServer  = 5
	ExitPartial = 6
)

// APIError captures structured errors returned by the Fenfa server or HTTP layer.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Code != "" && e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Code != "" {
		return e.Code
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}

func (e *APIError) ExitCode() int {
	switch e.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ExitAuth
	case http.StatusNotFound:
		return ExitNotFound
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return ExitUsage
	default:
		if e.StatusCode >= 500 || e.StatusCode == 0 {
			return ExitServer
		}
		return ExitGeneral
	}
}

// Client communicates with a Fenfa HTTP API server.
type Client struct {
	BaseURL      string
	UploadURL    string
	Token        string
	UserAgent    string
	HTTP         *http.Client
	UploadHTTP   *http.Client
}

// New constructs a Fenfa API client.
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL:   NormalizeServerURL(baseURL),
		Token:     strings.TrimSpace(token),
		UserAgent: "fenfa-cli",
		HTTP: &http.Client{
			Timeout: 30 * time.Second,
		},
		UploadHTTP: &http.Client{
			// Large installers can take several minutes on slow links; rely on context cancellation.
			Timeout: 0,
		},
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	if c.BaseURL == "" {
		return &APIError{StatusCode: http.StatusUnauthorized, Code: "NO_SERVER", Message: "server URL not configured (use `fenfa auth login` or --server / FENFA_SERVER)"}
	}
	endpoint := c.BaseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		reqBody = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reqBody)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Token != "" {
		req.Header.Set("X-Auth-Token", c.Token)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return &APIError{StatusCode: 0, Code: "NETWORK_ERROR", Message: err.Error()}
	}
	defer resp.Body.Close()

	return decodeEnvelope(resp, out)
}

func decodeEnvelope(resp *http.Response, out any) error {
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return &APIError{StatusCode: resp.StatusCode, Code: "READ_ERROR", Message: err.Error()}
	}

	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		if resp.StatusCode >= 400 {
			return &APIError{
				StatusCode: resp.StatusCode,
				Code:       "HTTP_ERROR",
				Message:    strings.TrimSpace(string(raw)),
			}
		}
		return fmt.Errorf("decode server response: %w", err)
	}

	if !env.OK || resp.StatusCode >= 400 {
		code := "API_ERROR"
		msg := http.StatusText(resp.StatusCode)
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

// Health checks GET /healthz.
func (c *Client) Health(ctx context.Context) (*HealthData, error) {
	var data HealthData
	if err := c.doJSON(ctx, http.MethodGet, "/healthz", nil, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

// WhoAmI checks GET /api/whoami and returns the token scope.
func (c *Client) WhoAmI(ctx context.Context) (*WhoAmIData, error) {
	var data WhoAmIData
	if err := c.doJSON(ctx, http.MethodGet, "/api/whoami", nil, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

// UploadConfig returns upload endpoint/storage info.
func (c *Client) UploadConfig(ctx context.Context) (*UploadConfigData, error) {
	var data UploadConfigData
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/upload-config", nil, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

type ListProductsOptions struct {
	Query     string
	Published string // "", "true", "false"
	Limit     int
	Offset    int
}

func (c *Client) ListProducts(ctx context.Context, opts ListProductsOptions) (*ProductListData, error) {
	q := url.Values{}
	if opts.Query != "" {
		q.Set("q", opts.Query)
	}
	if opts.Published != "" && opts.Published != "all" {
		q.Set("published", opts.Published)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Offset > 0 {
		q.Set("offset", strconv.Itoa(opts.Offset))
	}
	var data ProductListData
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/products", q, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (c *Client) GetProduct(ctx context.Context, idOrSlug string) (*ProductDetail, error) {
	var data ProductDetail
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/products/"+url.PathEscape(idOrSlug), nil, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (c *Client) CreateProduct(ctx context.Context, in ProductCreateInput) (*ProductSummary, error) {
	var wrap struct {
		Product ProductSummary `json:"product"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/admin/api/products", nil, in, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Product, nil
}

func (c *Client) UpdateProduct(ctx context.Context, idOrSlug string, in ProductUpdateInput) (*ProductSummary, error) {
	var wrap struct {
		Product ProductSummary `json:"product"`
	}
	if err := c.doJSON(ctx, http.MethodPut, "/admin/api/products/"+url.PathEscape(idOrSlug), nil, in, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Product, nil
}

func (c *Client) DeleteProduct(ctx context.Context, idOrSlug string) error {
	return c.doJSON(ctx, http.MethodDelete, "/admin/api/products/"+url.PathEscape(idOrSlug), nil, nil, nil)
}

func (c *Client) ListVariants(ctx context.Context) ([]Variant, error) {
	var wrap struct {
		Items []Variant `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/variants", nil, nil, &wrap); err != nil {
		return nil, err
	}
	return wrap.Items, nil
}

func (c *Client) CreateVariant(ctx context.Context, productIDOrSlug string, in VariantInput) (*Variant, error) {
	var wrap struct {
		Variant Variant `json:"variant"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/admin/api/products/"+url.PathEscape(productIDOrSlug)+"/variants", nil, in, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Variant, nil
}

func (c *Client) UpdateVariant(ctx context.Context, variantID string, in VariantInput) (*Variant, error) {
	var wrap struct {
		Variant Variant `json:"variant"`
	}
	if err := c.doJSON(ctx, http.MethodPut, "/admin/api/variants/"+url.PathEscape(variantID), nil, in, &wrap); err != nil {
		return nil, err
	}
	return &wrap.Variant, nil
}

func (c *Client) DeleteVariant(ctx context.Context, variantID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/admin/api/variants/"+url.PathEscape(variantID), nil, nil, nil)
}

func (c *Client) GetVariantStats(ctx context.Context, variantID string) (*VariantStatsData, error) {
	var data VariantStatsData
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/variants/"+url.PathEscape(variantID)+"/stats", nil, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (c *Client) DeleteRelease(ctx context.Context, releaseID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/admin/api/releases/"+url.PathEscape(releaseID), nil, nil, nil)
}

// ParseApp uploads a package to /admin/api/parse-app and returns extracted metadata.
func (c *Client) ParseApp(ctx context.Context, filePath string) (map[string]any, error) {
	var result map[string]any
	err := c.doMultipart(ctx, c.uploadBase()+"/admin/api/parse-app", "file", filePath, nil, nil, &result)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Upload uploads an installer package using /smart-upload (when Smart=true) or /upload.
func (c *Client) Upload(ctx context.Context, req UploadRequest) (*UploadResult, error) {
	fields := map[string]string{
		"variant_id": req.VariantID,
	}
	if req.Version != "" {
		fields["version"] = req.Version
	}
	if req.Build > 0 {
		fields["build"] = strconv.FormatInt(req.Build, 10)
	}
	if req.Channel != "" {
		fields["channel"] = req.Channel
	}
	if req.MinOS != "" {
		fields["min_os"] = req.MinOS
	}
	if req.Changelog != "" {
		fields["changelog"] = req.Changelog
	}

	path := "/upload"
	if req.Smart {
		path = "/smart-upload"
	}

	var result UploadResult
	if err := c.doMultipart(ctx, c.uploadBase()+path, "app_file", req.FilePath, fields, req.OnProgress, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) uploadBase() string {
	if c.UploadURL != "" {
		return NormalizeServerURL(c.UploadURL)
	}
	return c.BaseURL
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
	totalSize := st.Size()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)

	go func() {
		defer pw.Close()
		for k, v := range fields {
			if err := mw.WriteField(k, v); err != nil {
				_ = pw.CloseWithError(err)
				return
			}
		}
		part, err := mw.CreateFormFile(fileField, filepath.Base(filePath))
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		var dst io.Writer = part
		if onProgress != nil {
			dst = &progressWriter{w: part, total: totalSize, cb: onProgress}
		}
		if _, err := io.Copy(dst, f); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err := mw.Close(); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, pr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Token != "" {
		req.Header.Set("X-Auth-Token", c.Token)
	}

	httpClient := c.UploadHTTP
	if httpClient == nil {
		httpClient = c.HTTP
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return &APIError{StatusCode: 0, Code: "NETWORK_ERROR", Message: err.Error()}
	}
	defer resp.Body.Close()

	return decodeEnvelope(resp, out)
}

type progressWriter struct {
	w     io.Writer
	sent  int64
	total int64
	cb    func(sent, total int64)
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
	VariantID string
	AppID     string
	Query     string
	From      string
	To        string
	Limit     int
	Offset    int
}

func (c *Client) ListDevices(ctx context.Context, opts ListDevicesOptions) (*IOSDeviceListData, error) {
	q := url.Values{}
	if opts.VariantID != "" {
		q.Set("variant_id", opts.VariantID)
	}
	if opts.AppID != "" {
		q.Set("app_id", opts.AppID)
	}
	if opts.Query != "" {
		q.Set("q", opts.Query)
	}
	if opts.From != "" {
		q.Set("from", opts.From)
	}
	if opts.To != "" {
		q.Set("to", opts.To)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Offset > 0 {
		q.Set("offset", strconv.Itoa(opts.Offset))
	}
	var data IOSDeviceListData
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/ios_devices", q, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (c *Client) RegisterDevice(ctx context.Context, deviceID string) (map[string]any, error) {
	var data map[string]any
	if err := c.doJSON(ctx, http.MethodPost, "/admin/api/devices/"+url.PathEscape(deviceID)+"/register-apple", nil, nil, &data); err != nil {
		return nil, err
	}
	return data, nil
}

func (c *Client) BatchRegisterDevices(ctx context.Context, deviceIDs []string) (*BatchRegisterResult, error) {
	var data BatchRegisterResult
	body := map[string]any{"device_ids": deviceIDs}
	if err := c.doJSON(ctx, http.MethodPost, "/admin/api/devices/register-apple", nil, body, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (c *Client) AppleStatus(ctx context.Context) (*AppleStatusData, error) {
	var data AppleStatusData
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/apple/status", nil, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (c *Client) AppleListDevices(ctx context.Context) ([]map[string]any, error) {
	var data []map[string]any
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/apple/devices", nil, nil, &data); err != nil {
		return nil, err
	}
	return data, nil
}

type ListEventsOptions struct {
	Type      string
	AppID     string
	VariantID string
	ReleaseID string
	From      string
	To        string
	Limit     int
	Offset    int
}

func (c *Client) ListEvents(ctx context.Context, opts ListEventsOptions) (*EventListData, error) {
	q := url.Values{}
	if opts.Type != "" {
		q.Set("type", opts.Type)
	}
	if opts.AppID != "" {
		q.Set("app_id", opts.AppID)
	}
	if opts.VariantID != "" {
		q.Set("variant_id", opts.VariantID)
	}
	if opts.ReleaseID != "" {
		q.Set("release_id", opts.ReleaseID)
	}
	if opts.From != "" {
		q.Set("from", opts.From)
	}
	if opts.To != "" {
		q.Set("to", opts.To)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Offset > 0 {
		q.Set("offset", strconv.Itoa(opts.Offset))
	}
	var data EventListData
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/events", q, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (c *Client) ExportCSV(ctx context.Context, kind string, params url.Values, w io.Writer) error {
	if c.BaseURL == "" {
		return &APIError{StatusCode: http.StatusUnauthorized, Code: "NO_SERVER", Message: "server URL not configured"}
	}
	var path string
	switch kind {
	case "releases":
		path = "/admin/exports/releases.csv"
	case "events":
		path = "/admin/exports/events.csv"
	case "devices", "ios_devices":
		path = "/admin/exports/ios_devices.csv"
	default:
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
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Token != "" {
		req.Header.Set("X-Auth-Token", c.Token)
	}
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

func (c *Client) GetSettings(ctx context.Context) (*SystemSettings, error) {
	var data SystemSettings
	if err := c.doJSON(ctx, http.MethodGet, "/admin/api/settings", nil, nil, &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (c *Client) UpdateSettings(ctx context.Context, in SystemSettingsUpdate) (*SystemSettings, error) {
	var data SystemSettings
	if err := c.doJSON(ctx, http.MethodPut, "/admin/api/settings", nil, in, &data); err != nil {
		return nil, err
	}
	return &data, nil
}
