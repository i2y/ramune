package registry

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const npmRegistryURL = "https://registry.npmjs.org/"

// corgiAccept is the Accept header npm sends for packuments: the
// abbreviated metadata, which has what installing needs.
const corgiAccept = "application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8, */*"

// packument is a package's registry document: its dist-tags and its
// versions, each decoded when it is first used.
type packument struct {
	name     string
	distTags map[string]string
	versions map[string]json.RawMessage

	mu      sync.Mutex
	decoded map[string]*manifest
}

// manifest returns version's manifest, or nil.
func (p *packument) manifest(version string) *manifest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m, ok := p.decoded[version]; ok {
		return m
	}
	raw, ok := p.versions[version]
	if !ok {
		return nil
	}
	m, err := decodeManifest(raw)
	if err != nil {
		m = nil
	} else {
		if m.Name == "" {
			m.Name = p.name
		}
		m.Version = version
	}
	if p.decoded == nil {
		p.decoded = map[string]*manifest{}
	}
	p.decoded[version] = m
	return m
}

// client fetches packuments and tarballs from the registry. Packuments
// are fetched once per client; prefetch starts fetches in the background,
// at most fetchConcurrency at a time.
type client struct {
	ctx  context.Context
	cfg  *npmConfig
	http *http.Client

	mu         sync.Mutex
	packuments map[string]*packumentFetch
	sem        chan struct{}
	// certClients are the HTTP clients that present a client
	// certificate, by its certificate and key.
	certClients map[[2]string]*http.Client
}

type packumentFetch struct {
	done chan struct{}
	p    *packument
	err  error
}

const fetchConcurrency = 16

func newClient(ctx context.Context, cfg *npmConfig) (*client, error) {
	c := &client{
		ctx:         ctx,
		cfg:         cfg,
		packuments:  map[string]*packumentFetch{},
		sem:         make(chan struct{}, fetchConcurrency),
		certClients: map[[2]string]*http.Client{},
	}
	var err error
	if c.http, err = c.newHTTPClient(nil); err != nil {
		return nil, err
	}
	return c, nil
}

// newHTTPClient is an HTTP client with npm's TLS settings, proxies and
// redirects, presenting cert when it is not nil.
func (c *client) newHTTPClient(cert *tls.Certificate) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = fetchConcurrency
	transport.Proxy = func(req *http.Request) (*neturl.URL, error) { return c.cfg.proxyFor(req.URL) }
	tc, err := c.cfg.tlsConfig()
	if err != nil {
		return nil, err
	}
	if cert != nil {
		if tc == nil {
			tc = &tls.Config{}
		}
		tc.Certificates = []tls.Certificate{*cert}
	}
	if tc != nil {
		transport.TLSClientConfig = tc
	}
	return &http.Client{Transport: transport, Timeout: 5 * time.Minute, CheckRedirect: checkRedirect}, nil
}

// checkRedirect is make-fetch-happen's redirects: at most 20, and no
// authorization header from a redirect to another host name on.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 20 {
		return fmt.Errorf("maximum redirect reached at: %s", via[len(via)-1].URL)
	}
	for i, prev := range via {
		next := req
		if i+1 < len(via) {
			next = via[i+1]
		}
		if whatwgHostname(prev.URL) != whatwgHostname(next.URL) {
			req.Header.Del("Authorization")
			break
		}
	}
	return nil
}

// prepare is what a request to url for the package name carries, as npm
// sends it: npm-registry-fetch's authorization header, and the HTTP client
// that presents the client certificate.
func (c *client) prepare(url, name string) (*http.Client, string, error) {
	auth, err := c.cfg.authFor(url, name)
	if err != nil {
		return nil, "", err
	}
	cert, key, err := c.cfg.clientCert(auth)
	if err != nil {
		return nil, "", err
	}
	if cert == "" {
		return c.http, auth.header, nil
	}
	hc, err := c.certClient(cert, key)
	return hc, auth.header, err
}

// certClient is the HTTP client that presents a client certificate.
func (c *client) certClient(certPEM, keyPEM string) (*http.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := [2]string{certPEM, keyPEM}
	if hc, ok := c.certClients[k]; ok {
		return hc, nil
	}
	cert, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return nil, fmt.Errorf("npm config client certificate: %w", err)
	}
	hc, err := c.newHTTPClient(&cert)
	if err != nil {
		return nil, err
	}
	c.certClients[k] = hc
	return hc, nil
}

// packumentURL is pacote's packument URL: the package's registry, then the
// name with a scoped name's slash escaped.
func (c *client) packumentURL(name string) string {
	return strings.TrimRight(c.cfg.pickRegistry(name), "/") + "/" + strings.Replace(name, "/", "%2f", 1)
}

// prefetch starts fetching the packuments of names.
func (c *client) prefetch(names ...string) {
	for _, name := range names {
		c.start(name)
	}
}

func (c *client) start(name string) *packumentFetch {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f, ok := c.packuments[name]; ok {
		return f
	}
	f := &packumentFetch{done: make(chan struct{})}
	c.packuments[name] = f
	go func() {
		defer close(f.done)
		select {
		case c.sem <- struct{}{}:
		case <-c.ctx.Done():
			f.err = c.ctx.Err()
			return
		}
		defer func() { <-c.sem }()
		f.p, f.err = c.fetchPackument(c.ctx, name)
	}()
	return f
}

// packument returns name's packument.
func (c *client) packument(ctx context.Context, name string) (*packument, error) {
	f := c.start(name)
	select {
	case <-f.done:
		return f.p, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// notFoundError is a 404 from the registry.
type notFoundError struct{ name, url string }

func (e *notFoundError) Error() string {
	return fmt.Sprintf("404 Not Found - GET %s - '%s' is not in this registry", e.url, e.name)
}

func (c *client) fetchPackument(ctx context.Context, name string) (*packument, error) {
	url := c.packumentURL(name)
	body, err := c.get(ctx, url, corgiAccept, name)
	var nf *notFoundError
	if errors.As(err, &nf) {
		// A registry without abbreviated metadata may answer 404 for
		// them; npm then asks for the full document.
		body, err = c.get(ctx, url, "application/json", name)
	}
	if errors.As(err, &nf) {
		nf.name = name
		return nil, nf
	}
	if err != nil {
		return nil, err
	}
	var raw struct {
		Name     string                     `json:"name"`
		DistTags map[string]json.RawMessage `json:"dist-tags"`
		Versions map[string]json.RawMessage `json:"versions"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("invalid packument of %s from %s: %w", name, url, err)
	}
	p := &packument{name: name, distTags: map[string]string{}, versions: raw.Versions}
	for tag, v := range raw.DistTags {
		var s string
		if json.Unmarshal(v, &s) == nil {
			p.distTags[tag] = s
		}
	}
	return p, nil
}

// get fetches url for the package name, retrying network errors and the
// statuses npm retries (408, 420, 429 and 5xx) twice.
func (c *client) get(ctx context.Context, url, accept, name string) ([]byte, error) {
	hc, authz, err := c.prepare(url, name)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			wait := time.Duration(attempt*attempt) * 2 * time.Second
			var re *retryAfterError
			if errors.As(lastErr, &re) && re.after > 0 && re.after <= 30*time.Second {
				wait = re.after
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		body, err, retry := c.getOnce(ctx, hc, authz, url, accept)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry {
			break
		}
	}
	return nil, lastErr
}

type retryAfterError struct {
	status int
	url    string
	after  time.Duration
}

func (e *retryAfterError) Error() string {
	return fmt.Sprintf("%d %s - GET %s", e.status, http.StatusText(e.status), e.url)
}

func (c *client) getOnce(ctx context.Context, hc *http.Client, authz, url, accept string) ([]byte, error, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err, false
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "ramune")
	if authz != "" {
		req.Header.Set("Authorization", authz)
	}
	resp, err := hc.Do(req)
	if err != nil {
		var ne net.Error
		return nil, fmt.Errorf("GET %s: %w", url, err), ctx.Err() == nil && (errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("GET %s: %w", url, err), ctx.Err() == nil
		}
		return body, nil, false
	case resp.StatusCode == http.StatusNotFound:
		return nil, &notFoundError{url: url}, false
	case resp.StatusCode == 408 || resp.StatusCode == 420 || resp.StatusCode == 429 || resp.StatusCode >= 500:
		e := &retryAfterError{status: resp.StatusCode, url: url}
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			e.after = time.Duration(s) * time.Second
		}
		return nil, e, true
	}
	return nil, fmt.Errorf("%d %s - GET %s", resp.StatusCode, http.StatusText(resp.StatusCode), url), false
}

// openTarball starts downloading a resolved tarball URL, for the package
// of the directory name, retrying as get does until the response starts.
func (c *client) openTarball(ctx context.Context, resolved, name string) (io.ReadCloser, error) {
	url, err := c.cfg.tarballURL(resolved)
	if err != nil {
		return nil, err
	}
	hc, authz, err := c.prepare(url, name)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(time.Duration(attempt*attempt) * 2 * time.Second):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "ramune")
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		resp, err := hc.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("GET %s: %w", url, err)
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if resp.StatusCode == http.StatusOK {
			return resp.Body, nil
		}
		resp.Body.Close()
		lastErr = fmt.Errorf("%d %s - GET %s", resp.StatusCode, http.StatusText(resp.StatusCode), url)
		if !(resp.StatusCode == 408 || resp.StatusCode == 420 || resp.StatusCode == 429 || resp.StatusCode >= 500) {
			break
		}
	}
	return nil, lastErr
}
