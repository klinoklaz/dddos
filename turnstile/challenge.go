package turnstile

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"errors"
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

	hasUnsolvedNm string
	hasUnsolved   string
	hasNoUnsolved string
)

func init() {
	secret = make([]byte, 32)
	rand.Read(secret)
	hasUnsolvedNm = misc.ObfuscateCookieName("dddos_has_uslv")
	c := &http.Cookie{
		Path: "/",
		Name: hasUnsolvedNm,
	}
	// consider this senario: an html page survives a cache
	// eviction while its associating css resources didn't,
	// then visitors may see broken page if challenge is enabled.
	// to mitigate this, we use a cookie to ensure that if one
	// sub-resource is blocked, the visitor must do a challenge
	// after refreshing. not a perfect UX tho
	hasUnsolved = c.String()
	c.MaxAge = -1
	hasNoUnsolved = c.String()
	tokenName =
		misc.ObfuscateCookieName("dddos_cf_turnstile_tk")
	sessionName =
		misc.ObfuscateCookieName("dddos_challenge_free_session")
}

func Init() {
	t := config.Turnstile()
	content := htmlTpl
	if t.ChallengePage != "" {
		// file checked during config init
		content, _ = os.ReadFile(t.ChallengePage)
	}
	content = bytes.Replace(content,
		[]byte("__SITE_KEY__"), []byte(t.SiteKey), 1)
	content = bytes.Replace(content,
		[]byte("__TOKEN_NAME__"), []byte(tokenName), 1)
	page.Store(&content)
}

func Challenge(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Add("Set-Cookie", hasUnsolved)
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
	misc.SignHMAC(val[:24], val[:24])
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
	return misc.VerifyHMAC(buf[:24], buf[24:])
}

// IsIntact checks if any associating (sub-) resource of
// a cached page is blocked by turnstile
func IsIntact(w http.ResponseWriter, r *http.Request) (
	intact bool, err error,
) {
	if !config.Turnstile().Enabled() ||
		r.Method != http.MethodGet {
		return true, nil
	}
	if _, err = r.Cookie(hasUnsolvedNm); err == nil {
		if pass, err := CheckCookie(w, r); !pass {
			return false, errors.Join(err, Challenge(w))
		}
		// possible edge case (very unlikely tho):
		// 1. sub-resource 401
		// 2. refresh
		// 3. finish challenge
		// 4. another 401 in step 1 arrives late
		// 5. hasUnsolved re-added
		w.Header().Add("Set-Cookie", hasNoUnsolved)
	}
	return true, nil
}

// CheckCookie validates session cookie and turnstile token,
// it returns error only when token verification fails
func CheckCookie(w http.ResponseWriter, r *http.Request) (
	pass bool, err error,
) {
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
	w.Header().Add("Set-Cookie", hasNoUnsolved)
	w.Header().Add("Set-Cookie", token.String())
	w.Header().Add("Set-Cookie", session.String())
	return true, nil
}
