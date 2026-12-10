package apple

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Resource is the id/attributes shape shared by App Store Connect objects.
type Resource[T any] struct {
	ID         string `json:"id"`
	Attributes T      `json:"attributes"`
}

type BundleIDAttributes struct {
	Identifier string `json:"identifier"`
	Name       string `json:"name"`
	Platform   string `json:"platform"`
}

type CertificateAttributes struct {
	CertificateType    string `json:"certificateType"`
	SerialNumber       string `json:"serialNumber"`
	CertificateContent string `json:"certificateContent"`
	ExpirationDate     string `json:"expirationDate"`
}

type ProfileAttributes struct {
	Name           string `json:"name"`
	ProfileType    string `json:"profileType"`
	ProfileState   string `json:"profileState"`
	ProfileContent string `json:"profileContent"`
	UUID           string `json:"uuid"`
	ExpirationDate string `json:"expirationDate"`
}

const ProfileTypeIOSAdHoc = "IOS_APP_ADHOC"

// FindBundleID returns the iOS bundle ID resource with exactly identifier, or nil.
func (c *Client) FindBundleID(identifier string) (*Resource[BundleIDAttributes], error) {
	items, err := getAll[Resource[BundleIDAttributes]](c, "/bundleIds?limit=200&filter[identifier]="+url.QueryEscape(identifier))
	if err != nil {
		return nil, err
	}
	for i := range items {
		// The filter can match by prefix, so require an exact identifier.
		if items[i].Attributes.Identifier == identifier {
			return &items[i], nil
		}
	}
	return nil, nil
}

func (c *Client) CreateBundleID(identifier, name string) (*Resource[BundleIDAttributes], error) {
	var resp struct {
		Data Resource[BundleIDAttributes] `json:"data"`
	}
	err := c.doRequest(http.MethodPost, "/bundleIds", map[string]any{"data": map[string]any{
		"type": "bundleIds", "attributes": BundleIDAttributes{Identifier: identifier, Name: name, Platform: "IOS"},
	}}, &resp)
	if err != nil {
		return nil, err
	}
	return &resp.Data, nil
}

// ListDistributionCertificates lists Apple Distribution and legacy iOS
// Distribution certificates, the identities Ad Hoc profiles can embed.
func (c *Client) ListDistributionCertificates() ([]Resource[CertificateAttributes], error) {
	return getAll[Resource[CertificateAttributes]](c, "/certificates?limit=200&filter[certificateType]=DISTRIBUTION,IOS_DISTRIBUTION")
}

// CreateDistributionCertificate asks Apple to issue an Apple Distribution
// certificate for a PEM certificate signing request (RSA 2048).
func (c *Client) CreateDistributionCertificate(csrPEM string) (*Resource[CertificateAttributes], error) {
	var resp struct {
		Data Resource[CertificateAttributes] `json:"data"`
	}
	err := c.doRequest(http.MethodPost, "/certificates", map[string]any{"data": map[string]any{
		"type": "certificates", "attributes": map[string]string{"certificateType": "DISTRIBUTION", "csrContent": csrPEM},
	}}, &resp)
	if err != nil {
		return nil, err
	}
	return &resp.Data, nil
}

func (c *Client) RevokeCertificate(id string) error {
	return c.doRequest(http.MethodDelete, "/certificates/"+url.PathEscape(id), nil, nil)
}

// AdHocDevices returns the enabled devices an iOS Ad Hoc profile accepts.
func (c *Client) AdHocDevices() ([]Device, error) {
	devices, err := getAll[Device](c, "/devices?limit=200&filter[status]=ENABLED")
	if err != nil {
		return nil, err
	}
	var out []Device
	for _, d := range devices {
		switch d.Attributes.DeviceClass {
		case "IPHONE", "IPAD", "IPOD", "APPLE_WATCH", "APPLE_VISION_PRO":
			out = append(out, d)
		}
	}
	return out, nil
}

// BundleIDProfiles lists the profiles of a bundle ID resource.
func (c *Client) BundleIDProfiles(bundleResourceID string) ([]Resource[ProfileAttributes], error) {
	return getAll[Resource[ProfileAttributes]](c, "/bundleIds/"+url.PathEscape(bundleResourceID)+"/profiles?limit=200")
}

func (c *Client) DeleteProfile(id string) error {
	return c.doRequest(http.MethodDelete, "/profiles/"+url.PathEscape(id), nil, nil)
}

// CreateAdHocProfile creates an iOS Ad Hoc profile and returns it with its
// decoded .mobileprovision bytes. Profile names are unique per team, so the
// name carries a timestamp.
func (c *Client) CreateAdHocProfile(bundleResourceID, identifier, certificateID string, deviceIDs []string, now time.Time) (*Resource[ProfileAttributes], []byte, error) {
	if len(deviceIDs) == 0 {
		return nil, nil, errors.New("no enabled iPhone, iPad, or other Ad Hoc devices are registered with Apple")
	}
	name := []rune(fmt.Sprintf("Fenfa %s %s", now.UTC().Format("20060102150405"), identifier))
	devices := make([]map[string]string, len(deviceIDs))
	for i, id := range deviceIDs {
		devices[i] = map[string]string{"type": "devices", "id": id}
	}
	var resp struct {
		Data Resource[ProfileAttributes] `json:"data"`
	}
	err := c.doRequest(http.MethodPost, "/profiles", map[string]any{"data": map[string]any{
		"type":       "profiles",
		"attributes": map[string]string{"name": string(name[:min(len(name), 64)]), "profileType": ProfileTypeIOSAdHoc},
		"relationships": map[string]any{
			"bundleId":     map[string]any{"data": map[string]string{"type": "bundleIds", "id": bundleResourceID}},
			"certificates": map[string]any{"data": []map[string]string{{"type": "certificates", "id": certificateID}}},
			"devices":      map[string]any{"data": devices},
		},
	}}, &resp)
	if err != nil {
		return nil, nil, err
	}
	content, err := base64.StdEncoding.DecodeString(resp.Data.Attributes.ProfileContent)
	if err != nil || len(content) == 0 {
		return nil, nil, errors.New("Apple returned a profile without valid content")
	}
	return &resp.Data, content, nil
}
