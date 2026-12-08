package ramune

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"syscall"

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
	// Class names the cause's constructor: empty for Error, or
	// "SocketError" for undici's (fetchJSSource has it).
	Class   string   `json:"class,omitempty"`
	Message string   `json:"message"`
	Props   [][2]any `json:"props,omitempty"`
}

// newFetchCause is the cause for err, the error fetching a response, or
// reading its body, failed with.
func newFetchCause(err error) *fetchCause {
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

// fetchBodyError is an error reading a response body: the body's stream
// errors with a TypeError whose cause is undici's for it.
type fetchBodyError struct {
	err error
}

func (e *fetchBodyError) Error() string { return e.err.Error() }

func (e *fetchBodyError) Unwrap() error { return e.err }

// streamErrorCause gives the stream bridge the cause.
func (e *fetchBodyError) streamErrorCause() any { return newFetchCause(e.err) }
