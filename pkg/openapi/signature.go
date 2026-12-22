package openapi

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"net/url"
	"sort"
	"strings"
)

// PercentEncode implements Alibaba Cloud's percentEncode: RFC 3986 encoding
// where spaces become %20, '*' becomes %2A and '~' is left as is.
func PercentEncode(s string) string {
	e := url.QueryEscape(s)
	e = strings.ReplaceAll(e, "+", "%20")
	e = strings.ReplaceAll(e, "*", "%2A")
	e = strings.ReplaceAll(e, "%7E", "~")
	return e
}

// CanonicalQuery builds the canonicalized query string: all parameters except
// Signature, sorted by key, percent-encoded as key=value pairs joined by '&'.
func CanonicalQuery(params url.Values) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "Signature" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(PercentEncode(k))
		b.WriteByte('=')
		b.WriteString(PercentEncode(params.Get(k)))
	}
	return b.String()
}

// StringToSign builds the V1 string to sign for an HTTP method and params.
func StringToSign(method string, params url.Values) string {
	return method + "&" + PercentEncode("/") + "&" + PercentEncode(CanonicalQuery(params))
}

// Sign computes the Alibaba Cloud V1 signature: Base64(HMAC-SHA1(secret+"&", stringToSign)).
func Sign(method string, params url.Values, accessKeySecret string) string {
	mac := hmac.New(sha1.New, []byte(accessKeySecret+"&"))
	mac.Write([]byte(StringToSign(method, params)))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// VerifySignature compares a request signature in constant time.
func VerifySignature(method string, params url.Values, accessKeySecret, signature string) bool {
	expected := Sign(method, params, accessKeySecret)
	return hmac.Equal([]byte(expected), []byte(signature))
}
