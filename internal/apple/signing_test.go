package apple

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSigningEndpointsAgainstFakeAppStoreConnect(t *testing.T) {
	var created map[string]any
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Errorf("%s %s: missing bearer token", r.Method, r.URL)
		}
		switch {
		case r.URL.Path == "/bundleIds":
			w.Write([]byte(`{"data":[{"id":"B2","attributes":{"identifier":"com.example.app.widget"}},{"id":"B1","attributes":{"identifier":"com.example.app"}}]}`))
		case r.URL.Path == "/devices" && r.URL.Query().Get("page") == "":
			w.Write([]byte(`{"data":[{"id":"D1","attributes":{"deviceClass":"IPHONE"}},{"id":"D2","attributes":{"deviceClass":"APPLE_TV"}}],"links":{"next":"` + srv.URL + `/devices?page=2"}}`))
		case r.URL.Path == "/devices":
			w.Write([]byte(`{"data":[{"id":"D3","attributes":{"deviceClass":"IPAD"}}]}`))
		case r.URL.Path == "/certificates" && r.Method == http.MethodPost:
			json.NewDecoder(r.Body).Decode(&created)
			w.Write([]byte(`{"data":{"id":"C9","attributes":{"certificateType":"DISTRIBUTION","certificateContent":"Y2VydA=="}}}`))
		case r.URL.Path == "/profiles" && r.Method == http.MethodPost:
			json.NewDecoder(r.Body).Decode(&created)
			w.Write([]byte(`{"data":{"id":"P1","attributes":{"profileContent":"cHJvZmlsZQ==","uuid":"U1"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"errors":[{"code":"NOT_FOUND","detail":"` + r.URL.Path + `"}]}`))
		}
	}))
	defer srv.Close()

	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	c, err := NewClient("KEY", "ISSUER", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "TEAM")
	if err != nil {
		t.Fatal(err)
	}
	c.baseURL = srv.URL

	bundle, err := c.FindBundleID("com.example.app")
	if err != nil || bundle == nil || bundle.ID != "B1" {
		t.Fatalf("FindBundleID must pick the exact identifier: %+v, %v", bundle, err)
	}
	devices, err := c.AdHocDevices()
	var ids []string
	for _, d := range devices {
		ids = append(ids, d.ID)
	}
	if err != nil || strings.Join(ids, ",") != "D1,D3" {
		t.Fatalf("AdHocDevices must follow pages and skip Apple TV: %v, %v", ids, err)
	}
	profile, content, err := c.CreateAdHocProfile("B1", "com.example.app", "C1", ids, time.Unix(0, 0))
	if err != nil || profile.ID != "P1" || string(content) != "profile" {
		t.Fatalf("CreateAdHocProfile: %+v %q %v", profile, content, err)
	}
	rel, _ := json.Marshal(created["data"].(map[string]any)["relationships"])
	if !strings.Contains(string(rel), `"id":"D3"`) || !strings.Contains(string(rel), `"id":"C1"`) {
		t.Fatalf("profile request lacks devices or certificate: %s", rel)
	}
	if _, _, err := c.CreateAdHocProfile("B1", "com.example.app", "C1", nil, time.Now()); err == nil {
		t.Fatal("creating a profile without devices must fail before calling Apple")
	}
	cert, err := c.CreateDistributionCertificate("CSR PEM")
	attrs, _ := json.Marshal(created["data"].(map[string]any)["attributes"])
	if err != nil || cert.ID != "C9" || string(attrs) != `{"certificateType":"DISTRIBUTION","csrContent":"CSR PEM"}` {
		t.Fatalf("CreateDistributionCertificate: %+v %s %v", cert, attrs, err)
	}
}
