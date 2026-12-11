package lancache

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const FeedPath = "/internal/lan-cache/releases"
const FeedLimit = 20

// File identifies the exact signed artifact, including when a release is re-signed in place.
type File struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	URL    string `json:"url"`
}

func ValidDigest(value string) bool {
	return len(value) == sha256.Size*2 && strings.IndexFunc(value, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f')
	}) == -1
}

func FeedToken(key []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("fenfa-lan-cache-feed"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func Ticket(key []byte, digest, filename string, expires time.Time) string {
	stamp := strconv.FormatInt(expires.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "fenfa-lan-cache-file\n%s\n%s\n%s", stamp, digest, filename)
	return stamp + "." + hex.EncodeToString(mac.Sum(nil))
}

func ValidTicket(key []byte, digest, filename, ticket string, now time.Time) bool {
	stamp, _, ok := strings.Cut(ticket, ".")
	expires, err := strconv.ParseInt(stamp, 10, 64)
	return ok && err == nil && now.Unix() < expires &&
		hmac.Equal([]byte(ticket), []byte(Ticket(key, digest, filename, time.Unix(expires, 0))))
}

func FileURL(origin, digest, filename, ticket string) string {
	query := url.Values{"name": {filename}, "ticket": {ticket}}
	return origin + "/files/" + digest + "?" + query.Encode()
}
