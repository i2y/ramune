package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const npmRegistryURL = "https://registry.npmjs.org/"

// corgiAccept is the Accept header npm sends for packuments: the
// abbreviated metadata, which has what installing needs.
const corgiAccept = "application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8, */*"

// registryBaseURL is the npm registry's URL, or npm_config_registry's when
// that is set (npm reads it in any case), with a trailing slash.
func registryBaseURL() string {
	for _, key := range []string{"npm_config_registry", "NPM_CONFIG_REGISTRY"} {
		if u := os.Getenv(key); u != "" {
			return strings.TrimRight(u, "/") + "/"
		}
	}
	return npmRegistryURL
}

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
	ctx      context.Context
	registry string
	http     *http.Client

	mu         sync.Mutex
	packuments map[string]*packumentFetch
	sem        chan struct{}
}

type packumentFetch struct {
	done chan struct{}
	p    *packument
	err  error
}

const fetchConcurrency = 16

func newClient(ctx context.Context) *client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = fetchConcurrency
	return &client{
		ctx:        ctx,
		registry:   registryBaseURL(),
		http:       &http.Client{Transport: transport, Timeout: 5 * time.Minute},
		packuments: map[string]*packumentFetch{},
		sem:        make(chan struct{}, fetchConcurrency),
	}
}

// packumentURL is the packument's URL: a scoped name's slash is escaped,
// as npm escapes it.
func (c *client) packumentURL(name string) string {
	return c.registry + strings.Replace(name, "/", "%2f", 1)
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
	body, err := c.get(ctx, url, corgiAccept)
	var nf *notFoundError
	if errors.As(err, &nf) {
		// A registry without abbreviated metadata may answer 404 for
		// them; npm then asks for the full document.
		body, err = c.get(ctx, url, "application/json")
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

// get fetches url, retrying network errors and the statuses npm retries
// (408, 420, 429 and 5xx) twice.
func (c *client) get(ctx context.Context, url, accept string) ([]byte, error) {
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
		body, err, retry := c.getOnce(ctx, url, accept)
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

func (c *client) getOnce(ctx context.Context, url, accept string) ([]byte, error, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err, false
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "ramune")
	resp, err := c.http.Do(req)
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

// tarballURL is the URL a package's tarball is fetched from: npm's
// replace-registry-host default moves the npm registry's tarballs to the
// configured registry.
func (c *client) tarballURL(resolved string) string {
	if c.registry != npmRegistryURL && strings.HasPrefix(resolved, npmRegistryURL) {
		return c.registry + strings.TrimPrefix(resolved, npmRegistryURL)
	}
	return resolved
}

// openTarball starts downloading a tarball, retrying as get does until the
// response starts.
func (c *client) openTarball(ctx context.Context, resolved string) (io.ReadCloser, error) {
	url := c.tarballURL(resolved)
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
		resp, err := c.http.Do(req)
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
