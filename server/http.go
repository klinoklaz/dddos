package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/zeebo/xxh3"
	"go.uber.org/zap"

	"github.com/klinoklaz/dddos/cache"
	"github.com/klinoklaz/dddos/config"
	"github.com/klinoklaz/dddos/logger"
	"github.com/klinoklaz/dddos/misc"
	"github.com/klinoklaz/dddos/turnstile"
)

var invalidHost = misc.ShiftBlame(
	errors.New("invalid request host"), "invalid host")

type rpPanic struct {
	rcov any
}

func (r *rpPanic) Error() string {
	return fmt.Sprintf("reverse proxy panic: %v", r.rcov)
}

func ListenHTTP(shutdown func(*http.Server)) {
	cfg := config.Server()
	srv := &http.Server{
		Addr:         cfg.ListenAddr,
		Handler:      http.HandlerFunc(handle),
		IdleTimeout:  cfg.IdleTimeout.Val,
		ReadTimeout:  cfg.ReadTimeout.Val,
		WriteTimeout: cfg.WriteTimeout.Val,
	}
	shutdown(srv)
	logger.Get().Sugar().
		Infof("starting http server at %s", srv.Addr)

	var err error
	// support UDS for nginx setup to reduce loopback overhead
	if sock, ok := strings.CutPrefix(srv.Addr, "unix:"); ok {
		srv.Addr = ""
		err = listenUDS(srv, sock)
	} else {
		err = srv.ListenAndServe()
	}
	if err != http.ErrServerClosed {
		logger.Get().Fatal("can not start http server", zap.Error(err))
	}
}

func listenUDS(srv *http.Server, sock string) error {
	if err := os.RemoveAll(sock); err != nil {
		return fmt.Errorf("can't clean up stale sock file: %w", err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer func() {
		l.Close()
		os.Remove(sock)
	}()
	if err := os.Chmod(sock, 0666); err != nil {
		return err
	}
	return srv.Serve(l)
}

func handle(w http.ResponseWriter, r *http.Request) {
	rules := config.Rules()
	// save target in context to ensure consistency and
	// avoid race condition in hot reload
	target := rules.GetTarget(r.Host)
	r = r.WithContext(context.WithValue(
		r.Context(), misc.VoidVal, target))
	// measure concurrency
	inflightTotal.Add(1)
	defer inflightTotal.Add(-1)

	var err error
	if target == nil {
		w.WriteHeader(http.StatusBadRequest)
		err = invalidHost
	} else if r.Method != http.MethodGet &&
		r.Method != http.MethodHead &&
		r.Method != http.MethodOptions {
		err = handleDirect(w, r, false)
	} else if rules.AllowAuth &&
		(misc.Has3rdPartyCookie(r) ||
			r.Header.Get("Authorization") != "" ||
			r.URL.User != nil) {
		err = handleDirect(w, r, true)
	} else {
		err = handleCached(w, r)
	}

	if err == nil ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNRESET) {
		return
	}
	// unwrap joined errors
	var ze zap.Field
	if u, ok := err.(interface {
		Unwrap() []error
	}); ok {
		ze = zap.Errors("error", u.Unwrap())
	} else {
		ze = zap.Error(err)
	}
	// these errors can be triggered in high frequency,
	// sample them to reduce possibility of a DoS
	var ne *misc.NotMyError
	logger.Choose(errors.As(err, &ne)).Error(
		// sample by error type
		"http request"+ne.MsgSuffix(),
		ze,
		zap.String("method", r.Method),
		zap.String("host", r.Host),
		zap.String("uri", r.RequestURI),
		zap.String("client",
			misc.GetRealIP(r, config.Server().RealIPHeader)))
	// close connection after panic
	if _, ok := errors.AsType[*rpPanic](err); ok {
		w.Header().Set("Connection", "close")
		w.WriteHeader(http.StatusBadGateway)
		panic(http.ErrAbortHandler)
	}
}

func debug(r *http.Request, msg string) {
	if !logger.Get().Core().Enabled(zap.DebugLevel) {
		return // Debug() call alone eats up to 10% throughput
	}
	logger.Get().Debug(msg,
		zap.String("host", r.Host),
		zap.String("uri", r.RequestURI),
		zap.Any("header", r.Header),
		zap.String("client",
			misc.GetRealIP(r, config.Server().RealIPHeader)))
}

// directRP bypasses the caching layer
var directRP = httputil.ReverseProxy{
	Director: func(r *http.Request) {
		misc.ClearInternalCookie(r)
		target := r.Context().Value(misc.VoidVal).(*url.URL)
		r.URL.Host = target.Host
		r.URL.Scheme = target.Scheme
	},
}

func handleDirect(
	w http.ResponseWriter, r *http.Request, isAuth bool,
) (err error) {
	pass, err := turnstile.CheckCookie(w, r)
	var remark string
	if isAuth {
		remark = "cache bypass (auth)"
	} else {
		remark = "cache bypass (http method)"
	}
	if pass {
		debug(r, remark)
		w, record := hookStatistic(r, w, remark)
		defer func() {
			if e := recover(); e != nil {
				err = &rpPanic{rcov: e}
			}
			record(err)
		}()
		directRP.ServeHTTP(w, r)
		return err
	}
	debug(r, remark+" blocked by turnstile")
	// don't display challenge for non-get requests
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusUnauthorized)
		return err
	}
	return errors.Join(err, turnstile.Challenge(w))
}

// cachedRP forwards cache-miss requests to upstream
// and stores the responses into cache pool
var cachedRP = httputil.ReverseProxy{
	Director: func(r *http.Request) {
		r.Header.Del("Authorization")
		r.Header.Del("Cookie")
		r.URL.User = nil
		// avoid caching empty body
		if r.Method == http.MethodHead {
			r.Method = http.MethodGet
		}
		target := r.Context().Value(misc.VoidVal).(*url.URL)
		r.URL.Host = target.Host
		r.URL.Scheme = target.Scheme
	},
}

func handleCached(w http.ResponseWriter, r *http.Request) (err error) {
	key := keygen(r)
	entry, state := cache.Get(key)

	// time.Now() adds noticeable overhead on some platform,
	// this condition is important
	if state != cache.Ok {
		ctx, cancel := context.WithDeadlineCause(
			r.Context(),
			time.Now().Add(config.Server().FetchTimeout.Val),
			errors.New("request (cache miss) timeout"))
		defer cancel()
		r = r.WithContext(ctx)
	}

	switch state {
	case cache.Wait:
		if err = entry.Wait(r.Context()); err != nil {
			return err
		}
	case cache.Miss:
		cw := &cacheWriter{w: w, e: entry}
		// don't shadow the named return value
		if pass, err := turnstile.CheckCookie(w, r); !pass {
			// write challenge page to entry
			// so waiters don't get empty resp
			err = errors.Join(err, turnstile.Challenge(cw))
			debug(r, "cache miss blocked by turnstile")
			entry.Body = cw.buf.Bytes()
			cache.Commit(entry, key, false)
			return err
		}

		debug(r, "cache miss")
		w, record := hookStatistic(r, cw, "cache miss")
		defer func() {
			if e := recover(); e != nil {
				err = &rpPanic{rcov: e}
				cache.Commit(entry, key, false)
			}
			record(err)
		}()
		cachedRP.ServeHTTP(w, r)

		entry.Body = cw.buf.Bytes()
		// can be caused by implicit cw.Write?
		if entry.StatusCode == 0 {
			entry.StatusCode = http.StatusOK
		}
		cache.Commit(entry, key, !cw.filtered && !cw.tooBig)
		err = cw.err
		if err != nil {
			err = fmt.Errorf("serving fresh response: %w", err)
		}
		if cw.tooBig {
			err = errors.Join(err, fmt.Errorf(
				"response body (%s) exceeds max size, can't be cached",
				misc.ByteSize(len(cw.e.Body))))
		}
		return err
	default:
		inflightCached.Add(1)
		defer inflightCached.Add(-1)
	}

	intact, err := turnstile.IsIntact(w, r)
	if !intact {
		debug(r, "possible broken cached page")
		return err
	}
	// serve from cache, avoid unnecessary chunked transfer
	maps.Copy(w.Header(), entry.Header)
	if w.Header().Get("Content-Length") == "" {
		w.Header().Set("Content-Length",
			strconv.Itoa(len(entry.Body)))
	}
	w.WriteHeader(entry.StatusCode)
	if r.Method == http.MethodHead { // actually optional
		return nil
	}
	_, err = w.Write(entry.Body)
	if err != nil {
		err = fmt.Errorf("serving cached response: %w", err)
	}
	return err
}

var hashers = sync.Pool{
	New: func() any { return xxh3.New128() },
}

// keygen generates cache key from HTTP request info
func keygen(r *http.Request) cache.Hash {
	rules := config.Rules()
	h := hashers.Get().(*xxh3.Hasher128)
	h.Reset()
	defer hashers.Put(h)
	var prefix byte
	// from MDN docs: ...look for the string Mobi anywhere in
	// the UA string. If the device is large enough that it's
	// not marked with Mobi, you should serve your desktop site
	if rules.CheckMobile && strings.Contains(
		r.Header.Get("User-Agent"), "Mobi") {
		prefix |= 1
	}
	if r.Method == http.MethodOptions {
		prefix |= 1 << 1
	}
	h.Write([]byte{prefix})
	// avoid r.Host because it causes unnecessary cache misses
	// when same backend has many hostnames
	t := r.Context().Value(misc.VoidVal).(*url.URL)
	// append length to each string to ensure uniqueness
	order := binary.NativeEndian
	binary.Write(h, order,
		uint16(len(t.Scheme)+len(t.Host)))
	h.WriteString(t.Scheme)
	h.WriteString(t.Host)
	r.URL.RawQuery = r.URL.Query().Encode() // sort
	uri := r.URL.RequestURI()
	binary.Write(h, order, uint16(len(uri)))
	h.WriteString(uri)
	// assume vary header values can't be arrays
	for _, k := range rules.VaryHeaders {
		v := r.Header.Get(k)
		if v == "" {
			continue
		}
		binary.Write(h, order, uint16(len(k)+len(v)+1))
		h.WriteString(k)
		h.WriteString(":")
		h.WriteString(v)
	}
	return h.Sum128()
}

// cacheWriter decorates http.ResponseWriter
// for copying upstream response into cache
type cacheWriter struct {
	w        http.ResponseWriter
	e        *cache.Entry
	buf      bytes.Buffer
	err      error
	tooBig   bool // single entry hogs up too much cache capacity
	filtered bool // if status code is not in whitelist
}

func (cw *cacheWriter) Unwrap() http.ResponseWriter {
	return cw.w
}

// (implements http.ResponseWriter)
func (cw *cacheWriter) Header() http.Header {
	return cw.w.Header()
}

// (implements http.ResponseWriter)
func (cw *cacheWriter) Write(data []byte) (int, error) {
	cw.buf.Write(data)
	if !cw.tooBig && config.Cache().MaxBody.Lt(cw.buf.Len()) {
		cw.tooBig = true
	}
	// suppress the orginal error to ensure response body can
	// be fully copied into cache during multiple Write() calls
	if cw.err == nil {
		// http package detects HEAD requests for us, so no more check
		_, cw.err = cw.w.Write(data)
	}
	return len(data), nil
}

// (implements http.ResponseWriter)
func (d *cacheWriter) WriteHeader(statusCode int) {
	d.w.WriteHeader(statusCode)
	if r := config.Rules(); len(r.StatusFilter) > 0 &&
		!slices.Contains(r.StatusFilter, statusCode) {
		d.filtered = true
	}
	d.e.StatusCode = statusCode
	d.e.Header = d.w.Header().Clone()
	// didn't use ReverseProxy.ModifyResponse
	// to filter headers because turnstile cookies bypasses it
	d.e.Header.Del("Set-Cookie")
	d.e.Header.Del("Expires")
	d.e.Header.Del("Cache-Control")
}
