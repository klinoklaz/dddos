package turnstile

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/klinoklaz/dddos/config"
	"github.com/klinoklaz/dddos/misc"
)

//go:embed challenge.html
var htmlTpl []byte

var (
	page atomic.Pointer[[]byte] // stores the challenge page

	secret      []byte
	tokenName   string
	sessionName string
)

func init() {
	secret = make([]byte, 32)
	rand.Read(secret)
	// obfuscate cookie names to disrupt finger-printing
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("gh_cf_turnstile_tk"))
	b := mac.Sum(nil)
	tokenName = base64.URLEncoding.EncodeToString(b)[:16]
	mac.Reset()
	mac.Write([]byte("gh_challenge_free_session"))
	b = mac.Sum(nil)
	sessionName = base64.URLEncoding.EncodeToString(b)[:16]
}

func Init() {
	t := config.Turnstile()
	content := htmlTpl
	if t.ChallengePage != "" {
		// file checked during config init
		content, _ = os.ReadFile(t.ChallengePage)
	}
	content = bytes.Replace(htmlTpl,
		[]byte("__SITE_KEY__"), []byte(t.SiteKey), 1)
	content = bytes.Replace(content,
		[]byte("__TOKEN_NAME__"), []byte(tokenName), 1)
	page.Store(&content)
}

func Challenge(w http.ResponseWriter) error {
	w.Header().Add("Content-Type", "text/html")
	w.WriteHeader(http.StatusUnauthorized)
	_, err := w.Write(*page.Load())
	if err != nil {
		err = fmt.Errorf("turnstile challenge: %w", err)
	}
	return err
}

func newSessionCookie() string {
	var val [8 + 16 + 32]byte // timestamp + uuid + signature
	binary.Encode(val[:8], binary.BigEndian, time.Now().Unix())
	id := uuid.New()
	copy(val[8:24], id[:])
	mac := hmac.New(sha256.New, secret)
	mac.Write(val[:24])
	mac.Sum(val[:24])
	return base64.StdEncoding.EncodeToString(val[:])
}

func checkSessionCookie(val string, ttl time.Duration) bool {
	buf, err := base64.StdEncoding.DecodeString(val)
	if err != nil {
		return false
	}
	if len(buf) != 8+16+32 {
		return false
	}
	var ts int64
	binary.Decode(buf[:8], binary.BigEndian, &ts)
	if time.Since(time.Unix(ts, 0)) > ttl {
		return false // expired
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(buf[:24])
	if !hmac.Equal(mac.Sum(nil), buf[24:]) {
		return false // invalid signature
	}
	return true
}

func Has3rdPartyCookie(r *http.Request) bool {
	for _, c := range r.Cookies() {
		if c.Name != sessionName && c.Name != tokenName {
			return true
		}
	}
	return false
}

// CheckCookie validates session cookie and turnstile token,
// it returns error only when token verification fails
func CheckCookie(w http.ResponseWriter, r *http.Request) (
	pass bool, err error) {
	cfg := config.Turnstile()
	if !cfg.Enabled() {
		return true, nil
	}
	// has session cookie
	session, err := r.Cookie(sessionName)
	if err == nil && checkSessionCookie(
		session.Value, cfg.SessionTTL.Val) {
		return true, nil
	}
	// has token
	token, err := r.Cookie(tokenName)
	if err != nil {
		return false, nil
	}
	ip := ""
	addr, err := misc.GetParsedRealIP(
		r, config.Server().RealIPHeader)
	if err == nil {
		ip = addr.String()
	}
	// override ip error
	err = verify(token.Value, ip, r.Context())
	if err != nil {
		return false, misc.ShiftBlame(
			fmt.Errorf("check turnstile token: %w", err),
			"token validation failed")
	}
	// verification success:
	// clear token, issue session cookie
	token.MaxAge = -1
	token.Path = "/"
	token.Value = ""
	session = &http.Cookie{
		Path:   "/",
		Name:   sessionName,
		Value:  newSessionCookie(),
		MaxAge: int(cfg.SessionTTL.Val.Seconds()),
	}
	w.Header().Add("Set-Cookie", token.String())
	w.Header().Add("Set-Cookie", session.String())
	return true, nil
}
