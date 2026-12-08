package ramune

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/i2y/ramune/internal/nodeconst"
)

// The network errors of fetch's own steps, with undici's messages.
var (
	errFetchBadPort            = errors.New("bad port")
	errFetchRedirectCount      = errors.New("redirect count exceeded")
	errFetchUnexpectedRedirect = errors.New("unexpected redirect")
	errFetchRedirectScheme     = errors.New("URL scheme must be a HTTP(S) scheme")
)

// fetchMaxRedirects is the Fetch Standard's limit: a request's 21st
// redirect is a network error. https://fetch.spec.whatwg.org/#http-redirect-fetch
const fetchMaxRedirects = 20

// A fetchCause is the cause of the TypeError a fetch rejects with ("fetch
// failed") or its response body errors with ("terminated"), as Node's fetch
// (undici) makes it: an Error, or one of undici's errors, whose own
// properties after its message are Props, in Node's order.
type fetchCause struct {
	// Class names the cause's constructor: empty for Error, or one of
	// undici's error classes fetchJSSource has.
	Class string `json:"class,omitempty"`
	// Message is the message the cause is constructed with, if any.
	Message string   `json:"message,omitempty"`
	Props   [][2]any `json:"props,omitempty"`
	// Errors are an AggregateError's errors.
	Errors []*fetchCause `json:"errors,omitempty"`
}

// newFetchCause is the cause for err, the error fetching a response, or
// reading its body, failed with.
func newFetchCause(err error) *fetchCause {
	var timeout *fetchTimeoutError
	if errors.As(err, &timeout) {
		return timeout.cause()
	}
	var coding *fetchCodingError
	if errors.As(err, &coding) {
		// lib/zlib.js's error: errno, then code.
		return &fetchCause{Message: coding.e.message, Props: [][2]any{{"errno", coding.e.errno}, {"code", coding.e.code}}}
	}
	for _, own := range []error{errFetchBadPort, errFetchRedirectCount, errFetchUnexpectedRedirect, errFetchRedirectScheme} {
		if errors.Is(err, own) {
			return &fetchCause{Message: own.Error()}
		}
	}
	var attempts *fetchConnectError
	if errors.As(err, &attempts) {
		// lib/internal/errors.js's NodeAggregateError of the attempts'
		// errors, whose code is the first one's.
		cause := &fetchCause{Class: "AggregateError"}
		for _, attempt := range attempts.attempts {
			cause.Errors = append(cause.Errors, newFetchCause(attempt))
		}
		return cause
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsFetchCause(dnsErr)
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		if cause := socketFetchCause(opErr); cause != nil {
			return cause
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		// The server closed the connection before the response, or its
		// body, ended: undici's SocketError.
		return &fetchCause{Class: "SocketError", Message: "other side closed", Props: [][2]any{{"name", "SocketError"}, {"code", "UND_ERR_SOCKET"}}}
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return &fetchCause{Message: err.Error()}
}

// dnsFetchCause is lib/internal/errors.js's dnsException for the error
// getaddrinfo gave for a host: ENOTFOUND (EAI_NONAME's errno) for a name
// that does not resolve, EAI_AGAIN for a temporary failure, EAI_FAIL
// otherwise.
func dnsFetchCause(e *net.DNSError) *fetchCause {
	name := "EAI_FAIL"
	switch {
	case e.IsNotFound:
		name = "EAI_NONAME"
	case e.IsTimeout || e.IsTemporary:
		name = "EAI_AGAIN"
	}
	code := name
	if name == "EAI_NONAME" {
		code = "ENOTFOUND"
	}
	var props [][2]any
	if errno, ok := uvErrorValue(name); ok {
		props = append(props, [2]any{"errno", errno})
	}
	props = append(props, [2]any{"code", code}, [2]any{"syscall", "getaddrinfo"})
	message := "getaddrinfo " + code
	if e.Name != "" {
		message += " " + e.Name
		props = append(props, [2]any{"hostname", e.Name})
	}
	return &fetchCause{Message: message, Props: props}
}

// socketFetchCause is the cause for a socket operation's system error, as
// lib/net.js reports it: a connect's as exceptionWithHostPort (errno, code,
// syscall, address, port), a read's or write's as errnoException (errno,
// code, syscall). It is nil for another error.
func socketFetchCause(e *net.OpError) *fetchCause {
	var errno syscall.Errno
	if !errors.As(e.Err, &errno) {
		return nil
	}
	value := uvErrorCode(errno)
	code, ok := uvErrorName(value)
	if !ok {
		return nil
	}
	switch e.Op {
	case "dial":
		props := [][2]any{{"errno", value}, {"code", code}, {"syscall", "connect"}}
		message := "connect " + code
		if addr, ok := e.Addr.(*net.TCPAddr); ok {
			address := addr.IP.String()
			message += " " + address
			props = append(props, [2]any{"address", address})
			if addr.Port > 0 {
				message += fmt.Sprintf(":%d", addr.Port)
				props = append(props, [2]any{"port", addr.Port})
			}
		}
		return &fetchCause{Message: message, Props: props}
	case "read", "write":
		return &fetchCause{Message: e.Op + " " + code, Props: [][2]any{{"errno", value}, {"code", code}, {"syscall", e.Op}}}
	}
	return nil
}

// uvErrorName is the name of libuv's error code (util.getSystemErrorName),
// if the platform's tables have it.
func uvErrorName(code int) (string, bool) {
	if t := nodeconst.Current(); t != nil {
		for _, e := range t.UV {
			if int(e.Value) == code {
				return e.Name, true
			}
		}
	}
	return "", false
}

// uvErrorValue is the code of libuv's error UV_<name>, if the platform's
// tables have it.
func uvErrorValue(name string) (int, bool) {
	if t := nodeconst.Current(); t != nil {
		for _, e := range t.UV {
			if e.Name == name {
				return int(e.Value), true
			}
		}
	}
	return 0, false
}

// fetchConnectError is the error of a connection to a host that resolved
// to more than one address, each of which failed: lib/net.js's
// internalConnectMultiple fails with a NodeAggregateError of the attempts'
// errors, in the order they ended.
type fetchConnectError struct {
	err      error
	attempts []error
}

func (e *fetchConnectError) Error() string { return e.err.Error() }

func (e *fetchConnectError) Unwrap() error { return e.err }

// fetchBodyError is an error reading a response body: the body's stream
// errors with a TypeError whose cause is undici's for it.
type fetchBodyError struct {
	err error
}

func (e *fetchBodyError) Error() string { return e.err.Error() }

func (e *fetchBodyError) Unwrap() error { return e.err }

// streamErrorCause gives the stream bridge the cause.
func (e *fetchBodyError) streamErrorCause() any { return newFetchCause(e.err) }

// undici's timeouts, which every fetch has: connecting, TLS included, may
// take 10 seconds, the response's head may take 300 seconds after the
// request was written, and each read of the body may wait 300 seconds for
// data. The fetch manager holds them, so that tests can shorten them.
const (
	fetchConnectTimeout = 10 * time.Second
	fetchHeadersTimeout = 300 * time.Second
	fetchBodyTimeout    = 300 * time.Second
)

// A fetchTimeoutError is one of undici's timeout errors:
// ConnectTimeoutError, HeadersTimeoutError or BodyTimeoutError.
type fetchTimeoutError struct {
	class   string
	code    string
	message string
}

func (e *fetchTimeoutError) Error() string { return e.message }

// cause is the error as undici makes it: a ConnectTimeoutError has the
// message it was constructed with, the others assign theirs after name and
// code.
func (e *fetchTimeoutError) cause() *fetchCause {
	if e.class == "ConnectTimeoutError" {
		return &fetchCause{Class: e.class, Message: e.message, Props: [][2]any{{"name", e.class}, {"code", e.code}}}
	}
	return &fetchCause{Class: e.class, Props: [][2]any{{"name", e.class}, {"code", e.code}, {"message", e.message}}}
}

var (
	errFetchHeadersTimeout = &fetchTimeoutError{class: "HeadersTimeoutError", code: "UND_ERR_HEADERS_TIMEOUT", message: "Headers Timeout Error"}
	errFetchBodyTimeout    = &fetchTimeoutError{class: "BodyTimeoutError", code: "UND_ERR_BODY_TIMEOUT", message: "Body Timeout Error"}
)

// fetchTimeoutCause is the timeout that cancelled ctx, or nil.
func fetchTimeoutCause(ctx context.Context) error {
	var timeout *fetchTimeoutError
	if errors.As(context.Cause(ctx), &timeout) {
		return timeout
	}
	return nil
}

// fetchTimers runs undici's connect and headers timeouts over the round
// trips of a fetch, its redirects' included: a timeout cancels the fetch's
// context with its error as the cause.
type fetchTimers struct {
	cancel         context.CancelCauseFunc
	connectTimeout time.Duration
	headersTimeout time.Duration

	mu    sync.Mutex
	timer *time.Timer
	// The round trip's host and port, as GetConn names them, the number of
	// distinct addresses the host resolved to, and the addresses connected
	// to, as lib/net.js writes them.
	host, port string
	addresses  int
	attempted  []string
	// The errors of the connection attempts that failed, in the order
	// they ended.
	failed []error
}

// arm stops the running timer and starts one that cancels the fetch with
// timeout's error after d.
func (t *fetchTimers) arm(d time.Duration, timeout func() error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(d, func() { t.cancel(timeout()) })
}

// disarm stops the running timer.
func (t *fetchTimers) disarm() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

// connectError is undici's ConnectTimeoutError for a connection that took
// longer than d: it names the host and port, or, when the host resolved to
// more than one address, the addresses attempted (lib/net.js's
// autoSelectFamilyAttemptedAddresses).
func (t *fetchTimers) connectError(d time.Duration) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	message := "Connect Timeout Error"
	if t.addresses > 1 {
		message += " (attempted addresses: " + strings.Join(t.attempted, ", ") + ","
	} else {
		message += " (attempted address: " + t.host + ":" + t.port + ","
	}
	message += fmt.Sprintf(" timeout: %dms)", d.Milliseconds())
	return &fetchTimeoutError{class: "ConnectTimeoutError", code: "UND_ERR_CONNECT_TIMEOUT", message: message}
}

// attemptsError is err, the error a round trip failed with, or, when the
// host resolved to more than one address and connecting to each failed,
// a fetchConnectError of the attempts' errors.
func (t *fetchTimers) attemptsError(err error) error {
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "dial" {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.addresses < 2 || len(t.failed) == 0 {
		return err
	}
	return &fetchConnectError{err: err, attempts: append([]error(nil), t.failed...)}
}

// trace has the hooks that run the timers: getting a connection (dialing,
// resolving and the TLS handshake, or taking an idle one) may take the
// connect timeout, and once the request is written, its response's head
// the headers timeout.
func (t *fetchTimers) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		GetConn: func(hostPort string) {
			host, port, err := net.SplitHostPort(hostPort)
			if err != nil {
				host = hostPort
			}
			t.mu.Lock()
			t.host, t.port, t.addresses, t.attempted, t.failed = host, port, 0, nil, nil
			t.mu.Unlock()
			d := t.connectTimeout
			t.arm(d, func() error { return t.connectError(d) })
		},
		DNSDone: func(info httptrace.DNSDoneInfo) {
			distinct := map[string]bool{}
			for _, addr := range info.Addrs {
				distinct[addr.String()] = true
			}
			t.mu.Lock()
			t.addresses = len(distinct)
			t.mu.Unlock()
		},
		ConnectStart: func(network, addr string) {
			if host, port, err := net.SplitHostPort(addr); err == nil {
				addr = host + ":" + port
			}
			t.mu.Lock()
			t.attempted = append(t.attempted, addr)
			t.mu.Unlock()
		},
		ConnectDone: func(network, addr string, err error) {
			if err != nil {
				t.mu.Lock()
				t.failed = append(t.failed, err)
				t.mu.Unlock()
			}
		},
		GotConn: func(httptrace.GotConnInfo) { t.disarm() },
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				t.arm(t.headersTimeout, func() error { return errFetchHeadersTimeout })
			}
		},
	}
}

// fetchIdleBody is a response body each of whose reads may wait timeout
// for data, as undici's body timeout: the time between reads, while nobody
// wants more of the body, does not count.
type fetchIdleBody struct {
	io.ReadCloser
	ctx     context.Context
	cancel  context.CancelCauseFunc
	timeout time.Duration
	timer   *time.Timer
}

func (b *fetchIdleBody) Read(p []byte) (int, error) {
	if b.timer == nil {
		b.timer = time.AfterFunc(b.timeout, func() { b.cancel(errFetchBodyTimeout) })
	} else {
		b.timer.Reset(b.timeout)
	}
	n, err := b.ReadCloser.Read(p)
	b.timer.Stop()
	if err != nil && err != io.EOF {
		if timeout := fetchTimeoutCause(b.ctx); timeout != nil {
			err = timeout
		}
	}
	return n, err
}
