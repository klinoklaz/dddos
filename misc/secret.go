package misc

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"hash"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
)

var (
	secret     atomic.Pointer[[]byte]
	knownNames []string
)

var hashers = sync.Pool{
	New: func() any {
		return hmac.New(sha256.New, *secret.Load())
	},
}

func InitSecret(str *string) {
	scr, err := base64.StdEncoding.DecodeString(*str)
	defer secret.Store(&scr)
	// don't generate new secret everytime, so previously
	// issued signatures stay valid after program restart
	if err == nil && len(scr) == 32 {
		return
	}
	scr = make([]byte, 32)
	rand.Read(scr)
	*str = base64.StdEncoding.EncodeToString(scr)
}

// SignHMAC uses sha256 so the result sum is 32-byte
func SignHMAC(data, sum []byte) []byte {
	mac := hashers.Get().(hash.Hash)
	defer hashers.Put(mac)
	mac.Reset()
	mac.Write(data)
	return mac.Sum(sum)
}

func VerifyHMAC(data, sum []byte) bool {
	mac := hashers.Get().(hash.Hash)
	defer hashers.Put(mac)
	mac.Reset()
	mac.Write(data)
	return hmac.Equal(mac.Sum(nil), sum)
}

func Has3rdPartyCookie(r *http.Request) bool {
	for _, c := range r.Cookies() {
		if !slices.Contains(knownNames, c.Name) {
			return true
		}
	}
	return false
}

func ClearInternalCookie(r *http.Request) {
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if !slices.Contains(knownNames, c.Name) {
			r.AddCookie(c)
		}
	}
}

// ObfuscateCookieName is used to disrupt finger-printing
// (not concurrent safe)
func ObfuscateCookieName(name string) string {
	mac := hashers.Get().(hash.Hash)
	defer hashers.Put(mac)
	mac.Reset()
	mac.Write([]byte(name))
	name = base64.URLEncoding.EncodeToString(mac.Sum(nil))
	name = name[:16]
	knownNames = append(knownNames, name)
	return name
}
