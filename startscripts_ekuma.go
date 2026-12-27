//go:build !jsc

package ramune

import (
	"context"
	"runtime"
	"slices"
	"sync"

	"github.com/hajimehoshi/ekuma"
)

// startScript is a script that New runs in every Runtime with the same
// source. Parsing these takes most of the time of a start, so each is parsed
// once per process, and every Runtime binds the result.
type startScript struct {
	source string

	once    sync.Once
	unbound *ekuma.UnboundScript
	err     error
}

func (s *startScript) parse() (*ekuma.UnboundScript, error) {
	s.once.Do(func() {
		// Not under a Runtime's context: the result, or the error, is kept
		// for every Runtime of the process.
		s.unbound, s.err = ekuma.ParseUnboundScript(context.Background(), internalScriptName, s.source)
	})
	return s.unbound, s.err
}

// startScriptGroup holds the start scripts that belong to one option.
type startScriptGroup struct {
	scripts []*startScript
	ahead   sync.Once // parseAhead started for the group
}

func newStartScriptGroup(sources ...string) *startScriptGroup {
	g := &startScriptGroup{}
	for _, source := range sources {
		// Empty where a build tag leaves the feature out.
		if source != "" {
			g.scripts = append(g.scripts, &startScript{source: source})
		}
	}
	return g
}

// startScripts has the sources that the install functions of ekumaLoop pass
// to execLocked. One that is missing here works too, and is parsed again by
// every Runtime: TestStartScriptsAreShared finds it.
type startScripts struct {
	base     *startScriptGroup // of every Runtime
	web      *startScriptGroup // of a Runtime with the web platform layer
	node     *startScriptGroup // of a Runtime with NodeCompat
	bySource map[string]*startScript
}

var loadStartScripts = sync.OnceValue(func() *startScripts {
	s := &startScripts{
		base: newStartScriptGroup(
			ekumaHelpersJS,
			eventLoopJSSource(),
			inspectShimsJS,
			consoleRuntimeJS,
			wasmJS,
		),
		web: newStartScriptGroup(
			webEventsJSSource(),
			webMessagingJSSource(),
			webPerformanceJSSource(),
			webURLJSSource(),
			urlPatternJSSource(),
			webEncodingJSSource(false),
			webEncodingStreamsJSSource(),
			webStreamsJSSource(),
			streamBridgeJSSource(),
			webFileJSSource(),
			webFetchJSSource(),
			fileReaderJSSource,
			fetchJSSource(),
			webSocketClientJSSource(),
		),
		node: newStartScriptGroup(
			nodeCompatJSSource(),
			asyncSpawnJSSource(),
			asyncFSJSSource(),
			fsWatchJSSource(),
			vmJSSource(),
			asyncNetJSSource(),
			tcpServerJSSource(),
			dgramJSSource(),
			workerThreadsJSSource,
			http2JSSource(),
			sharedArrayBufferJSSource,
			socketsJSSource(),
			webCryptoJSSource(),
			bunCompatJSSource(),
			webviewJSSource(),
			cdpJSSource(),
			sqliteJSSource(),
			compressionJSSource,
			winterTCJSSource(),
		),
		bySource: make(map[string]*startScript),
	}
	for _, g := range []*startScriptGroup{s.base, s.web, s.node} {
		for _, script := range g.scripts {
			s.bySource[script.source] = script
		}
	}
	return s
})

// startScriptParsers is the most goroutines that parse start scripts ahead of
// the first Runtime.
const startScriptParsers = 4

// parseStartScriptsAhead starts to parse the scripts that a Runtime with cfg
// will run, once per process, while the engine goroutine sets up the Runtime.
// It does not wait: the engine goroutine parses what it reaches first.
func parseStartScriptsAhead(cfg *config) {
	parsers := min(runtime.GOMAXPROCS(0)-1, startScriptParsers)
	if parsers < 1 {
		return
	}
	all := loadStartScripts()
	groups := []*startScriptGroup{all.base}
	if cfg.webPlatform() {
		groups = append(groups, all.web)
	}
	if cfg.nodeCompat {
		groups = append(groups, all.node)
	}
	var scripts []*startScript
	for _, g := range groups {
		g.ahead.Do(func() { scripts = append(scripts, g.scripts...) })
	}
	if len(scripts) == 0 {
		return
	}
	// The longest first: the Runtime would wait for one that starts late.
	slices.SortStableFunc(scripts, func(a, b *startScript) int { return len(b.source) - len(a.source) })
	next := make(chan *startScript, len(scripts))
	for _, s := range scripts {
		next <- s
	}
	close(next)
	for range parsers {
		go func() {
			for s := range next {
				s.parse()
			}
		}()
	}
}

// parseLong parses code, a source too long for the cache: a start script at
// most once per process.
func (c *scriptCache) parseLong(ctx context.Context, vm *ekuma.VM, name, code string) (*ekuma.Script, error) {
	if name == internalScriptName {
		if s := loadStartScripts().bySource[code]; s != nil {
			unbound, err := s.parse()
			if err != nil {
				return nil, err
			}
			return vm.BindScript(unbound), nil
		}
		c.ownBytes += len(code)
	}
	return vm.ParseScript(ctx, name, code)
}
