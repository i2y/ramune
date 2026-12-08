// Code translated from llhttp 9.4.4 (https://github.com/nodejs/llhttp).
//
// Copyright Fedor Indutny, 2018.
//
// Permission is hereby granted, free of charge, to any person obtaining a
// copy of this software and associated documentation files (the
// "Software"), to deal in the Software without restriction, including
// without limitation the rights to use, copy, modify, merge, publish,
// distribute, sublicense, and/or sell copies of the Software, and to permit
// persons to whom the Software is furnished to do so, subject to the
// following conditions:
//
// The above copyright notice and this permission notice shall be included
// in all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS
// OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
// MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN
// NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
// DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
// OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE
// USE OR OTHER DEALINGS IN THE SOFTWARE.

package llhttp

import "unsafe"

// Type is llhttp_type_t.
type Type uint8

const (
	TypeBoth     Type = 0
	TypeRequest  Type = 1
	TypeResponse Type = 2
)

// Finish is llhttp_finish_t.
type Finish uint8

const (
	FinishSafe       Finish = 0
	FinishSafeWithCB Finish = 1
	FinishUnsafe     Finish = 2
)

// Errno is llhttp_errno_t.
type Errno int32

const (
	ErrOK                            Errno = 0
	ErrInternal                      Errno = 1
	ErrStrict                        Errno = 2
	ErrLFExpected                    Errno = 3
	ErrUnexpectedContentLength       Errno = 4
	ErrClosedConnection              Errno = 5
	ErrInvalidMethod                 Errno = 6
	ErrInvalidURL                    Errno = 7
	ErrInvalidConstant               Errno = 8
	ErrInvalidVersion                Errno = 9
	ErrInvalidHeaderToken            Errno = 10
	ErrInvalidContentLength          Errno = 11
	ErrInvalidChunkSize              Errno = 12
	ErrInvalidStatus                 Errno = 13
	ErrInvalidEOFState               Errno = 14
	ErrInvalidTransferEncoding       Errno = 15
	ErrCBMessageBegin                Errno = 16
	ErrCBHeadersComplete             Errno = 17
	ErrCBMessageComplete             Errno = 18
	ErrCBChunkHeader                 Errno = 19
	ErrCBChunkComplete               Errno = 20
	ErrPaused                        Errno = 21
	ErrPausedUpgrade                 Errno = 22
	ErrPausedH2Upgrade               Errno = 23
	ErrUser                          Errno = 24
	ErrCRExpected                    Errno = 25
	ErrCBURLComplete                 Errno = 26
	ErrCBStatusComplete              Errno = 27
	ErrCBHeaderFieldComplete         Errno = 28
	ErrCBHeaderValueComplete         Errno = 29
	ErrUnexpectedSpace               Errno = 30
	ErrCBReset                       Errno = 31
	ErrCBMethodComplete              Errno = 32
	ErrCBVersionComplete             Errno = 33
	ErrCBChunkExtensionNameComplete  Errno = 34
	ErrCBChunkExtensionValueComplete Errno = 35
	ErrCBProtocolComplete            Errno = 38
)

var errnoNames = map[Errno]string{
	ErrOK:                            "HPE_OK",
	ErrInternal:                      "HPE_INTERNAL",
	ErrStrict:                        "HPE_STRICT",
	ErrLFExpected:                    "HPE_LF_EXPECTED",
	ErrUnexpectedContentLength:       "HPE_UNEXPECTED_CONTENT_LENGTH",
	ErrClosedConnection:              "HPE_CLOSED_CONNECTION",
	ErrInvalidMethod:                 "HPE_INVALID_METHOD",
	ErrInvalidURL:                    "HPE_INVALID_URL",
	ErrInvalidConstant:               "HPE_INVALID_CONSTANT",
	ErrInvalidVersion:                "HPE_INVALID_VERSION",
	ErrInvalidHeaderToken:            "HPE_INVALID_HEADER_TOKEN",
	ErrInvalidContentLength:          "HPE_INVALID_CONTENT_LENGTH",
	ErrInvalidChunkSize:              "HPE_INVALID_CHUNK_SIZE",
	ErrInvalidStatus:                 "HPE_INVALID_STATUS",
	ErrInvalidEOFState:               "HPE_INVALID_EOF_STATE",
	ErrInvalidTransferEncoding:       "HPE_INVALID_TRANSFER_ENCODING",
	ErrCBMessageBegin:                "HPE_CB_MESSAGE_BEGIN",
	ErrCBHeadersComplete:             "HPE_CB_HEADERS_COMPLETE",
	ErrCBMessageComplete:             "HPE_CB_MESSAGE_COMPLETE",
	ErrCBChunkHeader:                 "HPE_CB_CHUNK_HEADER",
	ErrCBChunkComplete:               "HPE_CB_CHUNK_COMPLETE",
	ErrPaused:                        "HPE_PAUSED",
	ErrPausedUpgrade:                 "HPE_PAUSED_UPGRADE",
	ErrPausedH2Upgrade:               "HPE_PAUSED_H2_UPGRADE",
	ErrUser:                          "HPE_USER",
	ErrCRExpected:                    "HPE_CR_EXPECTED",
	ErrCBURLComplete:                 "HPE_CB_URL_COMPLETE",
	ErrCBStatusComplete:              "HPE_CB_STATUS_COMPLETE",
	ErrCBHeaderFieldComplete:         "HPE_CB_HEADER_FIELD_COMPLETE",
	ErrCBHeaderValueComplete:         "HPE_CB_HEADER_VALUE_COMPLETE",
	ErrUnexpectedSpace:               "HPE_UNEXPECTED_SPACE",
	ErrCBReset:                       "HPE_CB_RESET",
	ErrCBMethodComplete:              "HPE_CB_METHOD_COMPLETE",
	ErrCBVersionComplete:             "HPE_CB_VERSION_COMPLETE",
	ErrCBChunkExtensionNameComplete:  "HPE_CB_CHUNK_EXTENSION_NAME_COMPLETE",
	ErrCBChunkExtensionValueComplete: "HPE_CB_CHUNK_EXTENSION_VALUE_COMPLETE",
	ErrCBProtocolComplete:            "HPE_CB_PROTOCOL_COMPLETE",
}

// Name returns llhttp_errno_name's result for e and panics for a value outside
// the enumeration, whose C behavior is abort().
func (e Errno) Name() string {
	if name, ok := errnoNames[e]; ok {
		return name
	}
	panic("llhttp: invalid errno")
}

// Method is llhttp_method_t.
type Method uint8

const (
	MethodDelete       Method = 0
	MethodGet          Method = 1
	MethodHead         Method = 2
	MethodPost         Method = 3
	MethodPut          Method = 4
	MethodConnect      Method = 5
	MethodOptions      Method = 6
	MethodTrace        Method = 7
	MethodCopy         Method = 8
	MethodLock         Method = 9
	MethodMkcol        Method = 10
	MethodMove         Method = 11
	MethodPropfind     Method = 12
	MethodProppatch    Method = 13
	MethodSearch       Method = 14
	MethodUnlock       Method = 15
	MethodBind         Method = 16
	MethodRebind       Method = 17
	MethodUnbind       Method = 18
	MethodAcl          Method = 19
	MethodReport       Method = 20
	MethodMkactivity   Method = 21
	MethodCheckout     Method = 22
	MethodMerge        Method = 23
	MethodMSearch      Method = 24
	MethodNotify       Method = 25
	MethodSubscribe    Method = 26
	MethodUnsubscribe  Method = 27
	MethodPatch        Method = 28
	MethodPurge        Method = 29
	MethodMkcalendar   Method = 30
	MethodLink         Method = 31
	MethodUnlink       Method = 32
	MethodSource       Method = 33
	MethodPri          Method = 34
	MethodDescribe     Method = 35
	MethodAnnounce     Method = 36
	MethodSetup        Method = 37
	MethodPlay         Method = 38
	MethodPause        Method = 39
	MethodTeardown     Method = 40
	MethodGetParameter Method = 41
	MethodSetParameter Method = 42
	MethodRedirect     Method = 43
	MethodRecord       Method = 44
	MethodFlush        Method = 45
	MethodQuery        Method = 46
)

// Methods contains HTTP_METHOD_MAP's entries, in its order.
var Methods = []Method{
	MethodDelete,
	MethodGet,
	MethodHead,
	MethodPost,
	MethodPut,
	MethodConnect,
	MethodOptions,
	MethodTrace,
	MethodCopy,
	MethodLock,
	MethodMkcol,
	MethodMove,
	MethodPropfind,
	MethodProppatch,
	MethodSearch,
	MethodUnlock,
	MethodBind,
	MethodRebind,
	MethodUnbind,
	MethodAcl,
	MethodReport,
	MethodMkactivity,
	MethodCheckout,
	MethodMerge,
	MethodMSearch,
	MethodNotify,
	MethodSubscribe,
	MethodUnsubscribe,
	MethodPatch,
	MethodPurge,
	MethodMkcalendar,
	MethodLink,
	MethodUnlink,
	MethodSource,
	MethodQuery,
}

// AllMethods contains HTTP_ALL_METHOD_MAP's entries, in its order.
var AllMethods = []Method{
	MethodDelete,
	MethodGet,
	MethodHead,
	MethodPost,
	MethodPut,
	MethodConnect,
	MethodOptions,
	MethodTrace,
	MethodCopy,
	MethodLock,
	MethodMkcol,
	MethodMove,
	MethodPropfind,
	MethodProppatch,
	MethodSearch,
	MethodUnlock,
	MethodBind,
	MethodRebind,
	MethodUnbind,
	MethodAcl,
	MethodReport,
	MethodMkactivity,
	MethodCheckout,
	MethodMerge,
	MethodMSearch,
	MethodNotify,
	MethodSubscribe,
	MethodUnsubscribe,
	MethodPatch,
	MethodPurge,
	MethodMkcalendar,
	MethodLink,
	MethodUnlink,
	MethodSource,
	MethodPri,
	MethodDescribe,
	MethodAnnounce,
	MethodSetup,
	MethodPlay,
	MethodPause,
	MethodTeardown,
	MethodGetParameter,
	MethodSetParameter,
	MethodRedirect,
	MethodRecord,
	MethodFlush,
	MethodQuery,
}

var methodNames = map[Method]string{
	MethodDelete:       "DELETE",
	MethodGet:          "GET",
	MethodHead:         "HEAD",
	MethodPost:         "POST",
	MethodPut:          "PUT",
	MethodConnect:      "CONNECT",
	MethodOptions:      "OPTIONS",
	MethodTrace:        "TRACE",
	MethodCopy:         "COPY",
	MethodLock:         "LOCK",
	MethodMkcol:        "MKCOL",
	MethodMove:         "MOVE",
	MethodPropfind:     "PROPFIND",
	MethodProppatch:    "PROPPATCH",
	MethodSearch:       "SEARCH",
	MethodUnlock:       "UNLOCK",
	MethodBind:         "BIND",
	MethodRebind:       "REBIND",
	MethodUnbind:       "UNBIND",
	MethodAcl:          "ACL",
	MethodReport:       "REPORT",
	MethodMkactivity:   "MKACTIVITY",
	MethodCheckout:     "CHECKOUT",
	MethodMerge:        "MERGE",
	MethodMSearch:      "M-SEARCH",
	MethodNotify:       "NOTIFY",
	MethodSubscribe:    "SUBSCRIBE",
	MethodUnsubscribe:  "UNSUBSCRIBE",
	MethodPatch:        "PATCH",
	MethodPurge:        "PURGE",
	MethodMkcalendar:   "MKCALENDAR",
	MethodLink:         "LINK",
	MethodUnlink:       "UNLINK",
	MethodSource:       "SOURCE",
	MethodPri:          "PRI",
	MethodDescribe:     "DESCRIBE",
	MethodAnnounce:     "ANNOUNCE",
	MethodSetup:        "SETUP",
	MethodPlay:         "PLAY",
	MethodPause:        "PAUSE",
	MethodTeardown:     "TEARDOWN",
	MethodGetParameter: "GET_PARAMETER",
	MethodSetParameter: "SET_PARAMETER",
	MethodRedirect:     "REDIRECT",
	MethodRecord:       "RECORD",
	MethodFlush:        "FLUSH",
	MethodQuery:        "QUERY",
}

// MethodName returns llhttp_method_name's result and panics for a value
// outside the enumeration, whose C behavior is abort().
func MethodName(m Method) string {
	if name, ok := methodNames[m]; ok {
		return name
	}
	panic("llhttp: invalid method")
}

// Status is llhttp_status_t.
type Status int

const (
	StatusContinue                              Status = 100
	StatusSwitchingProtocols                    Status = 101
	StatusProcessing                            Status = 102
	StatusEarlyHints                            Status = 103
	StatusResponseIsStale                       Status = 110
	StatusRevalidationFailed                    Status = 111
	StatusDisconnectedOperation                 Status = 112
	StatusHeuristicExpiration                   Status = 113
	StatusMiscellaneousWarning                  Status = 199
	StatusOK                                    Status = 200
	StatusCreated                               Status = 201
	StatusAccepted                              Status = 202
	StatusNonAuthoritativeInformation           Status = 203
	StatusNoContent                             Status = 204
	StatusResetContent                          Status = 205
	StatusPartialContent                        Status = 206
	StatusMultiStatus                           Status = 207
	StatusAlreadyReported                       Status = 208
	StatusTransformationApplied                 Status = 214
	StatusImUsed                                Status = 226
	StatusMiscellaneousPersistentWarning        Status = 299
	StatusMultipleChoices                       Status = 300
	StatusMovedPermanently                      Status = 301
	StatusFound                                 Status = 302
	StatusSeeOther                              Status = 303
	StatusNotModified                           Status = 304
	StatusUseProxy                              Status = 305
	StatusSwitchProxy                           Status = 306
	StatusTemporaryRedirect                     Status = 307
	StatusPermanentRedirect                     Status = 308
	StatusBadRequest                            Status = 400
	StatusUnauthorized                          Status = 401
	StatusPaymentRequired                       Status = 402
	StatusForbidden                             Status = 403
	StatusNotFound                              Status = 404
	StatusMethodNotAllowed                      Status = 405
	StatusNotAcceptable                         Status = 406
	StatusProxyAuthenticationRequired           Status = 407
	StatusRequestTimeout                        Status = 408
	StatusConflict                              Status = 409
	StatusGone                                  Status = 410
	StatusLengthRequired                        Status = 411
	StatusPreconditionFailed                    Status = 412
	StatusPayloadTooLarge                       Status = 413
	StatusUriTooLong                            Status = 414
	StatusUnsupportedMediaType                  Status = 415
	StatusRangeNotSatisfiable                   Status = 416
	StatusExpectationFailed                     Status = 417
	StatusImATeapot                             Status = 418
	StatusPageExpired                           Status = 419
	StatusEnhanceYourCalm                       Status = 420
	StatusMisdirectedRequest                    Status = 421
	StatusUnprocessableEntity                   Status = 422
	StatusLocked                                Status = 423
	StatusFailedDependency                      Status = 424
	StatusTooEarly                              Status = 425
	StatusUpgradeRequired                       Status = 426
	StatusPreconditionRequired                  Status = 428
	StatusTooManyRequests                       Status = 429
	StatusRequestHeaderFieldsTooLargeUnofficial Status = 430
	StatusRequestHeaderFieldsTooLarge           Status = 431
	StatusLoginTimeout                          Status = 440
	StatusNoResponse                            Status = 444
	StatusRetryWith                             Status = 449
	StatusBlockedByParentalControl              Status = 450
	StatusUnavailableForLegalReasons            Status = 451
	StatusClientClosedLoadBalancedRequest       Status = 460
	StatusInvalidXForwardedFor                  Status = 463
	StatusRequestHeaderTooLarge                 Status = 494
	StatusSslCertificateError                   Status = 495
	StatusSslCertificateRequired                Status = 496
	StatusHTTPRequestSentToHttpsPort            Status = 497
	StatusInvalidToken                          Status = 498
	StatusClientClosedRequest                   Status = 499
	StatusInternalServerError                   Status = 500
	StatusNotImplemented                        Status = 501
	StatusBadGateway                            Status = 502
	StatusServiceUnavailable                    Status = 503
	StatusGatewayTimeout                        Status = 504
	StatusHTTPVersionNotSupported               Status = 505
	StatusVariantAlsoNegotiates                 Status = 506
	StatusInsufficientStorage                   Status = 507
	StatusLoopDetected                          Status = 508
	StatusBandwidthLimitExceeded                Status = 509
	StatusNotExtended                           Status = 510
	StatusNetworkAuthenticationRequired         Status = 511
	StatusWebServerUnknownError                 Status = 520
	StatusWebServerIsDown                       Status = 521
	StatusConnectionTimeout                     Status = 522
	StatusOriginIsUnreachable                   Status = 523
	StatusTimeoutOccured                        Status = 524
	StatusSslHandshakeFailed                    Status = 525
	StatusInvalidSslCertificate                 Status = 526
	StatusRailgunError                          Status = 527
	StatusSiteIsOverloaded                      Status = 529
	StatusSiteIsFrozen                          Status = 530
	StatusIdentityProviderAuthenticationError   Status = 561
	StatusNetworkReadTimeout                    Status = 598
	StatusNetworkConnectTimeout                 Status = 599
)

var statusNames = map[Status]string{
	StatusContinue:                              "CONTINUE",
	StatusSwitchingProtocols:                    "SWITCHING_PROTOCOLS",
	StatusProcessing:                            "PROCESSING",
	StatusEarlyHints:                            "EARLY_HINTS",
	StatusResponseIsStale:                       "RESPONSE_IS_STALE",
	StatusRevalidationFailed:                    "REVALIDATION_FAILED",
	StatusDisconnectedOperation:                 "DISCONNECTED_OPERATION",
	StatusHeuristicExpiration:                   "HEURISTIC_EXPIRATION",
	StatusMiscellaneousWarning:                  "MISCELLANEOUS_WARNING",
	StatusOK:                                    "OK",
	StatusCreated:                               "CREATED",
	StatusAccepted:                              "ACCEPTED",
	StatusNonAuthoritativeInformation:           "NON_AUTHORITATIVE_INFORMATION",
	StatusNoContent:                             "NO_CONTENT",
	StatusResetContent:                          "RESET_CONTENT",
	StatusPartialContent:                        "PARTIAL_CONTENT",
	StatusMultiStatus:                           "MULTI_STATUS",
	StatusAlreadyReported:                       "ALREADY_REPORTED",
	StatusTransformationApplied:                 "TRANSFORMATION_APPLIED",
	StatusImUsed:                                "IM_USED",
	StatusMiscellaneousPersistentWarning:        "MISCELLANEOUS_PERSISTENT_WARNING",
	StatusMultipleChoices:                       "MULTIPLE_CHOICES",
	StatusMovedPermanently:                      "MOVED_PERMANENTLY",
	StatusFound:                                 "FOUND",
	StatusSeeOther:                              "SEE_OTHER",
	StatusNotModified:                           "NOT_MODIFIED",
	StatusUseProxy:                              "USE_PROXY",
	StatusSwitchProxy:                           "SWITCH_PROXY",
	StatusTemporaryRedirect:                     "TEMPORARY_REDIRECT",
	StatusPermanentRedirect:                     "PERMANENT_REDIRECT",
	StatusBadRequest:                            "BAD_REQUEST",
	StatusUnauthorized:                          "UNAUTHORIZED",
	StatusPaymentRequired:                       "PAYMENT_REQUIRED",
	StatusForbidden:                             "FORBIDDEN",
	StatusNotFound:                              "NOT_FOUND",
	StatusMethodNotAllowed:                      "METHOD_NOT_ALLOWED",
	StatusNotAcceptable:                         "NOT_ACCEPTABLE",
	StatusProxyAuthenticationRequired:           "PROXY_AUTHENTICATION_REQUIRED",
	StatusRequestTimeout:                        "REQUEST_TIMEOUT",
	StatusConflict:                              "CONFLICT",
	StatusGone:                                  "GONE",
	StatusLengthRequired:                        "LENGTH_REQUIRED",
	StatusPreconditionFailed:                    "PRECONDITION_FAILED",
	StatusPayloadTooLarge:                       "PAYLOAD_TOO_LARGE",
	StatusUriTooLong:                            "URI_TOO_LONG",
	StatusUnsupportedMediaType:                  "UNSUPPORTED_MEDIA_TYPE",
	StatusRangeNotSatisfiable:                   "RANGE_NOT_SATISFIABLE",
	StatusExpectationFailed:                     "EXPECTATION_FAILED",
	StatusImATeapot:                             "IM_A_TEAPOT",
	StatusPageExpired:                           "PAGE_EXPIRED",
	StatusEnhanceYourCalm:                       "ENHANCE_YOUR_CALM",
	StatusMisdirectedRequest:                    "MISDIRECTED_REQUEST",
	StatusUnprocessableEntity:                   "UNPROCESSABLE_ENTITY",
	StatusLocked:                                "LOCKED",
	StatusFailedDependency:                      "FAILED_DEPENDENCY",
	StatusTooEarly:                              "TOO_EARLY",
	StatusUpgradeRequired:                       "UPGRADE_REQUIRED",
	StatusPreconditionRequired:                  "PRECONDITION_REQUIRED",
	StatusTooManyRequests:                       "TOO_MANY_REQUESTS",
	StatusRequestHeaderFieldsTooLargeUnofficial: "REQUEST_HEADER_FIELDS_TOO_LARGE_UNOFFICIAL",
	StatusRequestHeaderFieldsTooLarge:           "REQUEST_HEADER_FIELDS_TOO_LARGE",
	StatusLoginTimeout:                          "LOGIN_TIMEOUT",
	StatusNoResponse:                            "NO_RESPONSE",
	StatusRetryWith:                             "RETRY_WITH",
	StatusBlockedByParentalControl:              "BLOCKED_BY_PARENTAL_CONTROL",
	StatusUnavailableForLegalReasons:            "UNAVAILABLE_FOR_LEGAL_REASONS",
	StatusClientClosedLoadBalancedRequest:       "CLIENT_CLOSED_LOAD_BALANCED_REQUEST",
	StatusInvalidXForwardedFor:                  "INVALID_X_FORWARDED_FOR",
	StatusRequestHeaderTooLarge:                 "REQUEST_HEADER_TOO_LARGE",
	StatusSslCertificateError:                   "SSL_CERTIFICATE_ERROR",
	StatusSslCertificateRequired:                "SSL_CERTIFICATE_REQUIRED",
	StatusHTTPRequestSentToHttpsPort:            "HTTP_REQUEST_SENT_TO_HTTPS_PORT",
	StatusInvalidToken:                          "INVALID_TOKEN",
	StatusClientClosedRequest:                   "CLIENT_CLOSED_REQUEST",
	StatusInternalServerError:                   "INTERNAL_SERVER_ERROR",
	StatusNotImplemented:                        "NOT_IMPLEMENTED",
	StatusBadGateway:                            "BAD_GATEWAY",
	StatusServiceUnavailable:                    "SERVICE_UNAVAILABLE",
	StatusGatewayTimeout:                        "GATEWAY_TIMEOUT",
	StatusHTTPVersionNotSupported:               "HTTP_VERSION_NOT_SUPPORTED",
	StatusVariantAlsoNegotiates:                 "VARIANT_ALSO_NEGOTIATES",
	StatusInsufficientStorage:                   "INSUFFICIENT_STORAGE",
	StatusLoopDetected:                          "LOOP_DETECTED",
	StatusBandwidthLimitExceeded:                "BANDWIDTH_LIMIT_EXCEEDED",
	StatusNotExtended:                           "NOT_EXTENDED",
	StatusNetworkAuthenticationRequired:         "NETWORK_AUTHENTICATION_REQUIRED",
	StatusWebServerUnknownError:                 "WEB_SERVER_UNKNOWN_ERROR",
	StatusWebServerIsDown:                       "WEB_SERVER_IS_DOWN",
	StatusConnectionTimeout:                     "CONNECTION_TIMEOUT",
	StatusOriginIsUnreachable:                   "ORIGIN_IS_UNREACHABLE",
	StatusTimeoutOccured:                        "TIMEOUT_OCCURED",
	StatusSslHandshakeFailed:                    "SSL_HANDSHAKE_FAILED",
	StatusInvalidSslCertificate:                 "INVALID_SSL_CERTIFICATE",
	StatusRailgunError:                          "RAILGUN_ERROR",
	StatusSiteIsOverloaded:                      "SITE_IS_OVERLOADED",
	StatusSiteIsFrozen:                          "SITE_IS_FROZEN",
	StatusIdentityProviderAuthenticationError:   "IDENTITY_PROVIDER_AUTHENTICATION_ERROR",
	StatusNetworkReadTimeout:                    "NETWORK_READ_TIMEOUT",
	StatusNetworkConnectTimeout:                 "NETWORK_CONNECT_TIMEOUT",
}

// StatusName returns llhttp_status_name's result and panics for a value
// outside the enumeration, whose C behavior is abort().
func StatusName(code int) string {
	if name, ok := statusNames[Status(code)]; ok {
		return name
	}
	panic("llhttp: invalid status")
}

// Flag is llhttp_flags_t.
type Flag uint16

const (
	FlagConnectionKeepAlive Flag = 0x1
	FlagConnectionClose     Flag = 0x2
	FlagConnectionUpgrade   Flag = 0x4
	FlagChunked             Flag = 0x8
	FlagUpgrade             Flag = 0x10
	FlagContentLength       Flag = 0x20
	FlagSkipBody            Flag = 0x40
	FlagTrailing            Flag = 0x80
	FlagTransferEncoding    Flag = 0x200
)

// Lenient is llhttp_lenient_flags_t.
type Lenient uint16

const (
	LenientHeaders                Lenient = 0x1
	LenientChunkedLength          Lenient = 0x2
	LenientKeepAlive              Lenient = 0x4
	LenientTransferEncoding       Lenient = 0x8
	LenientVersion                Lenient = 0x10
	LenientDataAfterClose         Lenient = 0x20
	LenientOptionalLFAfterCR      Lenient = 0x40
	LenientOptionalCRLFAfterChunk Lenient = 0x80
	LenientOptionalCRBeforeLF     Lenient = 0x100
	LenientSpacesAfterChunkSize   Lenient = 0x200
	LenientHeaderValueRelaxed     Lenient = 0x400
)

// Settings is llhttp_settings_t. A nil field is an absent callback. The at
// slices alias the data passed to Execute and are valid only during the
// callback. Callback return values mean what they mean in C.
type Settings struct {
	OnMessageBegin func(p *Parser) int

	OnProtocol                    func(p *Parser, at []byte) int
	OnURL                         func(p *Parser, at []byte) int
	OnStatus                      func(p *Parser, at []byte) int
	OnMethod                      func(p *Parser, at []byte) int
	OnVersion                     func(p *Parser, at []byte) int
	OnHeaderField                 func(p *Parser, at []byte) int
	OnHeaderValue                 func(p *Parser, at []byte) int
	OnChunkExtensionName          func(p *Parser, at []byte) int
	OnChunkExtensionValue         func(p *Parser, at []byte) int
	OnHeadersComplete             func(p *Parser) int
	OnBody                        func(p *Parser, at []byte) int
	OnMessageComplete             func(p *Parser) int
	OnProtocolComplete            func(p *Parser) int
	OnURLComplete                 func(p *Parser) int
	OnStatusComplete              func(p *Parser) int
	OnMethodComplete              func(p *Parser) int
	OnVersionComplete             func(p *Parser) int
	OnHeaderFieldComplete         func(p *Parser) int
	OnHeaderValueComplete         func(p *Parser) int
	OnChunkExtensionNameComplete  func(p *Parser) int
	OnChunkExtensionValueComplete func(p *Parser) int
	OnChunkHeader                 func(p *Parser) int
	OnChunkComplete               func(p *Parser) int
	OnReset                       func(p *Parser) int
}

// SettingsInit zeroes settings, as llhttp_settings_init does.
func SettingsInit(settings *Settings) {
	*settings = Settings{}
}

// spanCallback reports a span from startData[start] to data[end]
// (spanBytes).
type spanCallback func(p *Parser, startData []byte, start int, data []byte, end int) int

// Parser is llhttp_t. Data is user data; everything else is private.
type Parser struct {
	Data any

	index                   int32
	spanPos0                int
	spanCB0                 spanCallback
	error                   Errno
	reason                  string
	errorPos                int
	current                 llparseState
	contentLength           uint64
	typ                     Type
	method                  Method
	httpMajor               uint8
	httpMinor               uint8
	headerState             uint8
	lenientFlags            Lenient
	upgrade                 uint8
	finish                  uint8
	flags                   Flag
	statusCode              uint16
	initialMessageCompleted uint8
	settings                *Settings

	// spanData0 is the data spanPos0 is a position in.
	spanData0   []byte
	callbackPos int
	spanStart   int
	spanEnd     int
	spanFlush   bool
}

// Init initializes p, as llhttp_init does.
func (p *Parser) Init(t Type, settings *Settings) {
	llhttp__internal_init(p)
	p.typ = t
	p.settings = settings
}

// Reset resets p to its start state, preserving type, settings, Data, and
// lenient flags, as llhttp_reset does.
func (p *Parser) Reset() {
	typ := p.typ
	settings := p.settings
	data := p.Data
	lenient := p.lenientFlags
	llhttp__internal_init(p)
	p.typ = typ
	p.settings = settings
	p.Data = data
	p.lenientFlags = lenient
}

// Execute parses data, as llhttp_execute does.
func (p *Parser) Execute(data []byte) Errno {
	return llhttp__internal_execute(p, data)
}

// Finish translates llhttp_finish.
func (p *Parser) Finish() Errno {
	if p.error != 0 {
		return ErrOK
	}
	switch Finish(p.finish) {
	case FinishSafeWithCB:
		err := p.invokeOnMessageComplete(-1)
		if err != 0 {
			return Errno(err)
		}
		return ErrOK
	case FinishSafe:
		return ErrOK
	case FinishUnsafe:
		p.reason = "Invalid EOF state"
		return ErrInvalidEOFState
	default:
		panic("llhttp: invalid finish state")
	}
}

// MessageNeedsEOF translates llhttp_message_needs_eof.
func (p *Parser) MessageNeedsEOF() bool {
	if p.typ == TypeRequest {
		return false
	}
	if p.statusCode/100 == 1 || p.statusCode == 204 || p.statusCode == 304 || p.flags&FlagSkipBody != 0 {
		return false
	}
	if p.flags&FlagTransferEncoding != 0 && p.flags&FlagChunked == 0 {
		return true
	}
	if p.flags&(FlagChunked|FlagContentLength) != 0 {
		return false
	}
	return true
}

// ShouldKeepAlive translates llhttp_should_keep_alive.
func (p *Parser) ShouldKeepAlive() bool {
	if p.httpMajor > 0 && p.httpMinor > 0 {
		if p.flags&FlagConnectionClose != 0 {
			return false
		}
	} else if p.flags&FlagConnectionKeepAlive == 0 {
		return false
	}
	return !p.MessageNeedsEOF()
}

// Pause translates llhttp_pause. Do not call it from a callback; callbacks
// pause by returning ErrPaused.
func (p *Parser) Pause() {
	if p.error != ErrOK {
		return
	}
	p.error = ErrPaused
	p.reason = "Paused"
}

// Resume translates llhttp_resume.
func (p *Parser) Resume() {
	if p.error != ErrPaused {
		return
	}
	p.error = 0
}

// ResumeAfterUpgrade translates llhttp_resume_after_upgrade.
func (p *Parser) ResumeAfterUpgrade() {
	if p.error != ErrPausedUpgrade {
		return
	}
	p.error = 0
}

func (p *Parser) Errno() Errno                 { return p.error }
func (p *Parser) ErrorReason() string          { return p.reason }
func (p *Parser) SetErrorReason(reason string) { p.reason = reason }
func (p *Parser) ErrorPos() int                { return p.errorPos }
func (p *Parser) Type() Type                   { return p.typ }
func (p *Parser) Method() Method               { return p.method }
func (p *Parser) HTTPMajor() uint8             { return p.httpMajor }
func (p *Parser) HTTPMinor() uint8             { return p.httpMinor }
func (p *Parser) StatusCode() int              { return int(p.statusCode) }
func (p *Parser) Upgrade() bool                { return p.upgrade != 0 }
func (p *Parser) Flags() Flag                  { return p.flags }
func (p *Parser) ContentLength() uint64        { return p.contentLength }

func (p *Parser) setLenient(flag Lenient, enabled bool) {
	if enabled {
		p.lenientFlags |= flag
	} else {
		p.lenientFlags &^= flag
	}
}

func (p *Parser) SetLenientHeaders(enabled bool)       { p.setLenient(LenientHeaders, enabled) }
func (p *Parser) SetLenientChunkedLength(enabled bool) { p.setLenient(LenientChunkedLength, enabled) }
func (p *Parser) SetLenientKeepAlive(enabled bool)     { p.setLenient(LenientKeepAlive, enabled) }
func (p *Parser) SetLenientTransferEncoding(enabled bool) {
	p.setLenient(LenientTransferEncoding, enabled)
}
func (p *Parser) SetLenientVersion(enabled bool)        { p.setLenient(LenientVersion, enabled) }
func (p *Parser) SetLenientDataAfterClose(enabled bool) { p.setLenient(LenientDataAfterClose, enabled) }
func (p *Parser) SetLenientOptionalLFAfterCR(enabled bool) {
	p.setLenient(LenientOptionalLFAfterCR, enabled)
}
func (p *Parser) SetLenientOptionalCRBeforeLF(enabled bool) {
	p.setLenient(LenientOptionalCRBeforeLF, enabled)
}
func (p *Parser) SetLenientOptionalCRLFAfterChunk(enabled bool) {
	p.setLenient(LenientOptionalCRLFAfterChunk, enabled)
}
func (p *Parser) SetLenientSpacesAfterChunkSize(enabled bool) {
	p.setLenient(LenientSpacesAfterChunkSize, enabled)
}
func (p *Parser) SetLenientHeaderValueRelaxed(enabled bool) {
	p.setLenient(LenientHeaderValueRelaxed, enabled)
}

func invokeCallback(p *Parser, pos int, cb func(*Parser) int) int {
	if cb == nil {
		return 0
	}
	p.callbackPos = pos
	return cb(p)
}

func invokeSpanCallback(p *Parser, startData []byte, start int, data []byte, end int, cb func(*Parser, []byte) int, name string) int {
	if cb == nil {
		return 0
	}
	p.spanStart = start
	p.spanEnd = end
	err := cb(p, spanBytes(startData, start, data, end))
	if err == -1 {
		p.SetErrorReason("Span callback error in " + name)
		return int(ErrUser)
	}
	return err
}

// spanBytes is the span from startData[start] to data[end], the bytes
// between llhttp's two C pointers. They are positions in the same data unless
// an Execute inside a callback moved the span's start into its own data, as
// the C pointer moves into that call's buffer. Then the span is the bytes
// between the two positions when both lie in one of the slices, as when one
// slice is part of the other, and nil otherwise, where C's pointers would
// span two buffers.
func spanBytes(startData []byte, start int, data []byte, end int) []byte {
	if start <= end && len(startData) == len(data) && unsafe.SliceData(startData) == unsafe.SliceData(data) {
		return data[start:end]
	}
	dataBase := uintptr(unsafe.Pointer(unsafe.SliceData(data)))
	startBase := uintptr(unsafe.Pointer(unsafe.SliceData(startData)))
	from := startBase + uintptr(start)
	to := dataBase + uintptr(end)
	if from > to {
		return nil
	}
	if from >= dataBase {
		return data[from-dataBase : end]
	}
	if to <= startBase+uintptr(len(startData)) {
		return startData[start : to-startBase]
	}
	return nil
}

func (p *Parser) invokeOnMessageComplete(pos int) int {
	if p.settings == nil {
		return 0
	}
	return invokeCallback(p, pos, p.settings.OnMessageComplete)
}

func llhttp__on_message_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnMessageComplete)
}

func llhttp__on_message_begin(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnMessageBegin)
}
func llhttp__on_protocol(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnProtocol, "on_protocol")
}
func llhttp__on_protocol_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnProtocolComplete)
}
func llhttp__on_url(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnURL, "on_url")
}
func llhttp__on_url_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnURLComplete)
}
func llhttp__on_status(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnStatus, "on_status")
}
func llhttp__on_status_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnStatusComplete)
}
func llhttp__on_method(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnMethod, "on_method")
}
func llhttp__on_method_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnMethodComplete)
}
func llhttp__on_version(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnVersion, "on_version")
}
func llhttp__on_version_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnVersionComplete)
}
func llhttp__on_header_field(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnHeaderField, "on_header_field")
}
func llhttp__on_header_field_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnHeaderFieldComplete)
}
func llhttp__on_header_value(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnHeaderValue, "on_header_value")
}
func llhttp__on_header_value_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnHeaderValueComplete)
}
func llhttp__on_headers_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnHeadersComplete)
}
func llhttp__on_body(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnBody, "on_body")
}
func llhttp__on_chunk_header(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnChunkHeader)
}
func llhttp__on_chunk_extension_name(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnChunkExtensionName, "on_chunk_extension_name")
}
func llhttp__on_chunk_extension_name_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnChunkExtensionNameComplete)
}
func llhttp__on_chunk_extension_value(s *Parser, startData []byte, start int, data []byte, end int) int {
	if s.settings == nil {
		return 0
	}
	return invokeSpanCallback(s, startData, start, data, end, s.settings.OnChunkExtensionValue, "on_chunk_extension_value")
}
func llhttp__on_chunk_extension_value_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnChunkExtensionValueComplete)
}
func llhttp__on_chunk_complete(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnChunkComplete)
}
func llhttp__on_reset(s *Parser, p, endp int) int {
	if s.settings == nil {
		return 0
	}
	return invokeCallback(s, p, s.settings.OnReset)
}

// llhttp__before_headers_complete translates http.c's function of the same name.
func llhttp__before_headers_complete(parser *Parser, p, endp int) int {
	if parser.flags&FlagUpgrade != 0 && parser.flags&FlagConnectionUpgrade != 0 {
		if parser.typ == TypeRequest || parser.statusCode == 101 {
			parser.upgrade = 1
		} else {
			parser.upgrade = 0
		}
	} else if parser.method == MethodConnect {
		parser.upgrade = 1
	} else {
		parser.upgrade = 0
	}
	return 0
}

// llhttp__after_headers_complete translates http.c's function of the same name.
func llhttp__after_headers_complete(parser *Parser, p, endp int) int {
	hasBody := parser.flags&FlagChunked != 0 || parser.contentLength > 0
	if (parser.upgrade != 0 && (parser.method == MethodConnect || parser.flags&FlagSkipBody != 0 || !hasBody)) ||
		(parser.typ == TypeResponse && parser.statusCode == 101) {
		return 1
	}
	if parser.typ == TypeResponse && parser.statusCode == 100 {
		return 0
	}
	if parser.flags&FlagSkipBody != 0 ||
		(parser.typ == TypeResponse && (parser.statusCode == 102 || parser.statusCode == 103 || parser.statusCode == 204 || parser.statusCode == 304)) {
		return 0
	} else if parser.flags&FlagChunked != 0 {
		return 2
	} else if parser.flags&FlagTransferEncoding != 0 {
		if parser.typ == TypeRequest && parser.lenientFlags&LenientChunkedLength == 0 && parser.lenientFlags&LenientTransferEncoding == 0 {
			return 5
		}
		return 4
	}
	if parser.flags&FlagContentLength == 0 {
		if !parser.MessageNeedsEOF() {
			return 0
		}
		return 4
	} else if parser.contentLength == 0 {
		return 0
	}
	return 3
}

// llhttp__after_message_complete translates http.c's function of the same name.
func llhttp__after_message_complete(parser *Parser, p, endp int) int {
	shouldKeepAlive := parser.ShouldKeepAlive()
	parser.finish = uint8(FinishSafe)
	parser.flags = 0
	if shouldKeepAlive {
		return 1
	}
	return 0
}
