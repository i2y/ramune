package ramune_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/i2y/ramune"
)

func newResourceTimingRuntime(t *testing.T) *ramune.Runtime {
	t.Helper()
	r, err := ramune.New(ramune.WithFetch())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	return r
}

func evalResourceScript(t *testing.T, r *ramune.Runtime, script string) map[string]any {
	t.Helper()
	v, err := r.EvalAsync(script)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	defer v.Close()
	s, err := v.GoString()
	if err != nil {
		t.Fatalf("result: %v", err)
	}
	if strings.HasPrefix(s, "ERROR:") {
		t.Fatalf("JS assertion failed: %s", strings.TrimPrefix(s, "ERROR:"))
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("result is not JSON: %q: %v", s, err)
	}
	if msg, ok := out["error"].(string); ok {
		t.Fatalf("JS assertion failed: %s", msg)
	}
	return out
}

func num(v any) float64 {
	n, _ := v.(float64)
	return n
}

func TestResourceTimingPlainTimestampsAndFields(t *testing.T) {
	body := strings.Repeat("hello", 20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	r := newResourceTimingRuntime(t)
	defer r.Close()

	out := evalResourceScript(t, r, fmt.Sprintf(`(async function(){
		function fail(m){throw new Error(m)}
		try {
			performance.clearResourceTimings();
			var response = await fetch('%s/path?x=1');
			var text = await response.text();
			if (text !== %q) fail('body mismatch');
			await new Promise(function(resolve){setTimeout(resolve,0)});
			var entries = performance.getEntriesByType('resource');
			if (entries.length !== 1) fail('entries '+entries.length);
			var e = entries[0];
			if (!(e.startTime > 0)) fail('startTime '+e.startTime);
			if (e.startTime !== e.fetchStart) fail('startTime '+e.startTime+' fetchStart '+e.fetchStart);
			if (!(e.fetchStart <= e.domainLookupStart)) fail('fetchStart <= domainLookupStart');
			if (!(e.domainLookupStart <= e.domainLookupEnd)) fail('domain lookup order');
			if (!(e.domainLookupEnd <= e.connectStart)) fail('domainLookupEnd <= connectStart');
			if (!(e.connectStart <= e.connectEnd)) fail('connect order');
			if (!(e.connectEnd <= e.requestStart)) fail('connectEnd <= requestStart');
			if (!(e.requestStart <= e.responseStart)) fail('requestStart <= responseStart');
			if (!(e.responseStart <= e.responseEnd)) fail('responseStart <= responseEnd');
			if (e.duration !== e.responseEnd - e.startTime) fail('duration');
			if (e.secureConnectionStart !== 0) fail('secureConnectionStart');
			if (e.redirectStart !== 0 || e.redirectEnd !== 0) fail('redirect times');
			return JSON.stringify({entry:e});
		} catch (err) { return 'ERROR:' + (err && err.message || err); }
	})()`, srv.URL, body))
	entry, ok := out["entry"].(map[string]any)
	if !ok {
		t.Fatalf("no entry object in %#v", out)
	}
	if got := entry["initiatorType"]; got != "fetch" {
		t.Errorf("initiatorType = %#v", got)
	}
	if got := entry["nextHopProtocol"]; got != "http/1.1" {
		t.Errorf("nextHopProtocol = %#v", got)
	}
	if got := entry["responseStatus"]; num(got) != 200 {
		t.Errorf("responseStatus = %#v", got)
	}
	if got := entry["contentType"]; got != "text/plain" {
		t.Errorf("contentType = %#v", got)
	}
	if got := entry["deliveryType"]; got != "" {
		t.Errorf("deliveryType = %#v", got)
	}
	if got, want := num(entry["encodedBodySize"]), float64(len(body)); got != want {
		t.Errorf("encodedBodySize = %v, want %v", got, want)
	}
	if got, want := num(entry["decodedBodySize"]), float64(len(body)); got != want {
		t.Errorf("decodedBodySize = %v, want %v", got, want)
	}
	if got, want := num(entry["transferSize"]), float64(len(body)+300); got != want {
		t.Errorf("transferSize = %v, want %v", got, want)
	}
	if got := entry["name"]; got != srv.URL+"/path?x=1" {
		t.Errorf("name = %#v", got)
	}
	if got := entry["renderBlockingStatus"]; got != "non-blocking" {
		t.Errorf("renderBlockingStatus = %#v", got)
	}
}

func TestResourceTimingGzipSizes(t *testing.T) {
	plain := []byte(strings.Repeat("compressible plaintext ", 30))
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, _ = zw.Write(plain)
	_ = zw.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "gzip, deflate" {
			http.Error(w, "unexpected Accept-Encoding "+r.Header.Get("Accept-Encoding"), 400)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "text/plain")
		w.Write(compressed.Bytes())
	}))
	defer srv.Close()
	r := newResourceTimingRuntime(t)
	defer r.Close()

	out := evalResourceScript(t, r, fmt.Sprintf(`(async function(){
		try {
			performance.clearResourceTimings();
			var response = await fetch('%s/gzip');
			if (response.status !== 200) fail('status ' + response.status + ': ' + await response.text());
			// fetch decodes the body; the headers stay as they arrived.
			if (response.headers.get('content-encoding') !== 'gzip') fail('content-encoding ' + response.headers.get('content-encoding'));
			if (response.headers.get('content-length') !== '%d') fail('content-length ' + response.headers.get('content-length'));
			var text = await response.text();
			if (text.length !== %d) fail('decoded body length '+text.length);
			await new Promise(function(resolve){setTimeout(resolve,0)});
			var e = performance.getEntriesByType('resource')[0];
			if (!e) fail('no entry');
			return JSON.stringify({entry:e});
			function fail(m){throw new Error(m)}
		} catch (err) { return 'ERROR:' + (err && err.message || err); }
	})()`, srv.URL, compressed.Len(), len(plain)))
	entry := out["entry"].(map[string]any)
	if got, want := num(entry["encodedBodySize"]), float64(compressed.Len()); got != want {
		t.Errorf("encodedBodySize = %v, want %v", got, want)
	}
	if got, want := num(entry["decodedBodySize"]), float64(len(plain)); got != want {
		t.Errorf("decodedBodySize = %v, want %v", got, want)
	}
	if got, want := num(entry["transferSize"]), float64(compressed.Len()+300); got != want {
		t.Errorf("transferSize = %v, want %v", got, want)
	}
	if got := entry["contentEncoding"]; got != "gzip" {
		t.Errorf("contentEncoding = %#v", got)
	}
}

// A request that names its own Accept-Encoding sends it as it is, and still
// gets the body decoded: fetch removes the codings it supports from every
// body (handle content codings), whoever asked for them. A coding it does not
// support stays in the body, and the entry reports it as "@unknown".
func TestResourceTimingExplicitAcceptEncoding(t *testing.T) {
	plain := []byte(strings.Repeat("compressible plaintext ", 30))
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, _ = zw.Write(plain)
	_ = zw.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "gzip, compress" {
			http.Error(w, "unexpected Accept-Encoding "+r.Header.Get("Accept-Encoding"), 400)
			return
		}
		if r.URL.Path == "/compress" {
			// A coding fetch does not support; the bytes are gzip's, to
			// show that fetch leaves them alone.
			w.Header().Set("Content-Encoding", "compress")
		} else {
			w.Header().Set("Content-Encoding", "gzip")
		}
		w.Write(compressed.Bytes())
	}))
	defer srv.Close()
	r := newResourceTimingRuntime(t)
	defer r.Close()

	out := evalResourceScript(t, r, fmt.Sprintf(`(async function(){
		try {
			performance.clearResourceTimings();
			var init = { headers: { 'accept-encoding': 'gzip, compress' } };
			var response = await fetch('%s/gzip', init);
			if (response.status !== 200) fail('status ' + response.status + ': ' + await response.text());
			if (response.headers.get('content-encoding') !== 'gzip') fail('content-encoding ' + response.headers.get('content-encoding'));
			var text = await response.text();
			if (text.length !== %d) fail('decoded body length ' + text.length);
			response = await fetch('%s/compress', init);
			if (response.status !== 200) fail('status ' + response.status + ': ' + await response.text());
			var body = new Uint8Array(await response.arrayBuffer());
			if (body.length !== %d || body[0] !== 0x1f || body[1] !== 0x8b) fail('the body is not the bytes sent');
			await new Promise(function(resolve){setTimeout(resolve,0)});
			var entries = performance.getEntriesByType('resource');
			if (entries.length !== 2) fail(entries.length + ' entries');
			return JSON.stringify({gzip:entries[0], compress:entries[1]});
			function fail(m){throw new Error(m)}
		} catch (err) { return 'ERROR:' + (err && err.message || err); }
	})()`, srv.URL, len(plain), srv.URL, compressed.Len()))
	for _, c := range []struct {
		name     string
		decoded  int
		encoding string
	}{
		{"gzip", len(plain), "gzip"},
		{"compress", compressed.Len(), "@unknown"},
	} {
		entry := out[c.name].(map[string]any)
		if got, want := num(entry["encodedBodySize"]), float64(compressed.Len()); got != want {
			t.Errorf("%s: encodedBodySize = %v, want %v", c.name, got, want)
		}
		if got, want := num(entry["decodedBodySize"]), float64(c.decoded); got != want {
			t.Errorf("%s: decodedBodySize = %v, want %v", c.name, got, want)
		}
		if got := entry["contentEncoding"]; got != c.encoding {
			t.Errorf("%s: contentEncoding = %#v, want %q", c.name, got, c.encoding)
		}
	}
}

func TestResourceTimingReusedConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	r := newResourceTimingRuntime(t)
	defer r.Close()

	out := evalResourceScript(t, r, fmt.Sprintf(`(async function(){
		try {
			performance.clearResourceTimings();
			await (await fetch('%s/one')).text();
			await new Promise(function(resolve){setTimeout(resolve,0)});
			await (await fetch('%s/two')).text();
			await new Promise(function(resolve){setTimeout(resolve,0)});
			var entries = performance.getEntriesByType('resource');
			if (entries.length !== 2) throw new Error('entries '+entries.length);
			var e = entries[1];
			return JSON.stringify({fetchStart:e.fetchStart, connectStart:e.connectStart, connectEnd:e.connectEnd,
				domainLookupStart:e.domainLookupStart, domainLookupEnd:e.domainLookupEnd});
		} catch (err) { return 'ERROR:' + (err && err.message || err); }
	})()`, srv.URL, srv.URL))
	for _, key := range []string{"connectStart", "connectEnd", "domainLookupStart", "domainLookupEnd"} {
		if got, want := num(out[key]), num(out["fetchStart"]); got != want {
			t.Errorf("%s = %v, want fetchStart %v (reused connection is clamped)", key, got, want)
		}
	}
}

func TestResourceTimingRedirect(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusFound)
	})
	mux.HandleFunc("/final", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "done")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := newResourceTimingRuntime(t)
	defer r.Close()

	out := evalResourceScript(t, r, fmt.Sprintf(`(async function(){
		try {
			performance.clearResourceTimings();
			var response = await fetch('%s/redirect');
			await response.text();
			if (!response.redirected) throw new Error('response.redirected false');
			await new Promise(function(resolve){setTimeout(resolve,0)});
			var e = performance.getEntriesByType('resource')[0];
			if (!e) throw new Error('no entry');
			if (!(e.redirectStart >= e.startTime)) throw new Error('redirectStart order');
			if (!(e.redirectStart <= e.redirectEnd)) throw new Error('redirect order');
			if (!(e.redirectEnd <= e.fetchStart)) throw new Error('redirectEnd <= fetchStart');
			if (!(e.fetchStart <= e.requestStart && e.requestStart <= e.responseEnd)) throw new Error('final hop order');
			return JSON.stringify({entry:e});
		} catch (err) { return 'ERROR:' + (err && err.message || err); }
	})()`, srv.URL))
	entry := out["entry"].(map[string]any)
	if got := entry["name"]; got != srv.URL+"/final" {
		t.Errorf("name = %#v, want final URL", got)
	}
	if num(entry["redirectStart"]) == 0 || num(entry["redirectEnd"]) == 0 {
		t.Errorf("redirect timestamps are zero: %#v", entry)
	}
}

func TestResourceTimingNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	r := newResourceTimingRuntime(t)
	defer r.Close()

	out := evalResourceScript(t, r, fmt.Sprintf(`(async function(){
		try {
			performance.clearResourceTimings();
			var failed = false;
			try { await fetch('%s/'); } catch (e) { failed = true; }
			if (!failed) throw new Error('fetch did not fail');
			await new Promise(function(resolve){setTimeout(resolve,0)});
			var e = performance.getEntriesByType('resource')[0];
			if (!e) throw new Error('no network-error entry');
			if (e.responseStatus !== 0) throw new Error('responseStatus '+e.responseStatus);
			if (e.fetchStart !== e.startTime) throw new Error('start/fetch start');
			if (!(e.responseEnd >= e.startTime)) throw new Error('end order');
			if (e.domainLookupStart !== 0 || e.connectStart !== 0 || e.requestStart !== 0 || e.responseStart !== 0) throw new Error('opaque timing exposed network detail');
			return JSON.stringify({entry:e});
		} catch (err) { return 'ERROR:' + (err && err.message || err); }
	})()`, url))
	entry := out["entry"].(map[string]any)
	if got := entry["nextHopProtocol"]; got != "" {
		t.Errorf("nextHopProtocol = %#v", got)
	}
	if got := entry["contentType"]; got != "" {
		t.Errorf("contentType = %#v", got)
	}
}

func TestResourceTimingNoEntriesForDataAndBlob(t *testing.T) {
	r := newResourceTimingRuntime(t)
	defer r.Close()
	evalResourceScript(t, r, `(async function(){
		try {
			performance.clearResourceTimings();
			var blob = new Blob(['abc'], {type:'text/plain'});
			var url = URL.createObjectURL(blob);
			if ((await (await fetch(url)).text()) !== 'abc') throw new Error('blob body');
			if ((await (await fetch('data:text/plain,xyz')).text()) !== 'xyz') throw new Error('data body');
			await new Promise(function(resolve){setTimeout(resolve,0)});
			if (performance.getEntriesByType('resource').length !== 0) throw new Error('local schemes produced entries');
			return JSON.stringify({ok:true});
		} catch (err) { return 'ERROR:' + (err && err.message || err); }
	})()`)
}

func TestResourceTimingServerTimingAndToJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Server-Timing", `cache;desc="Cache, Read";dur=23.2, db;dur=53, cache;desc=again`)
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	r := newResourceTimingRuntime(t)
	defer r.Close()

	out := evalResourceScript(t, r, fmt.Sprintf(`(async function(){
		try {
			performance.clearResourceTimings();
			await (await fetch('%s/')).text();
			await new Promise(function(resolve){setTimeout(resolve,0)});
			var e = performance.getEntriesByType('resource')[0];
			if (!e) throw new Error('no entry');
			var st = e.serverTiming;
			if (!Array.isArray(st) || !Object.isFrozen(st)) throw new Error('serverTiming is not a frozen array');
			if (st.length !== 3) throw new Error('serverTiming length '+st.length);
			if (st[0].name !== 'cache' || st[0].description !== 'Cache, Read' || st[0].duration !== 23.2) throw new Error('first metric '+JSON.stringify(st[0]));
			if (st[1].name !== 'db' || st[1].description !== '' || st[1].duration !== 53) throw new Error('second metric');
			if (st[2].name !== 'cache' || st[2].description !== 'again') throw new Error('duplicate metric');
			var json = e.toJSON();
			['name','entryType','startTime','duration','initiatorType','deliveryType','nextHopProtocol','redirectStart','redirectEnd','fetchStart','domainLookupStart','domainLookupEnd','connectStart','connectEnd','secureConnectionStart','requestStart','responseStart','responseEnd','transferSize','encodedBodySize','decodedBodySize','responseStatus','renderBlockingStatus','contentType','contentEncoding','serverTiming'].forEach(function(k){
				if (!(k in json)) throw new Error('toJSON missing '+k);
			});
			return JSON.stringify({json:json, direct:e.serverTiming[0].toJSON()});
		} catch (err) { return 'ERROR:' + (err && err.message || err); }
	})()`, srv.URL))
	jsonEntry := out["json"].(map[string]any)
	if got := jsonEntry["entryType"]; got != "resource" {
		t.Errorf("toJSON entryType = %#v", got)
	}
	direct := out["direct"].(map[string]any)
	if direct["name"] != "cache" || num(direct["duration"]) != 23.2 || direct["description"] != "Cache, Read" {
		t.Errorf("PerformanceServerTiming.toJSON = %#v", direct)
	}
}

func TestResourceTimingBufferFullSecondaryBufferAndClear(t *testing.T) {
	r := newResourceTimingRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		performance.clearResourceTimings();
		performance.setResourceTimingBufferSize(1);
		var internal = __ramuneWebInternal;
		function synthetic(name) {
			internal.markResourceTiming({
				name: name, startTime: performance.now(), postRedirectStartTime: performance.now(),
				finalNetworkRequestStartTime: performance.now(), finalNetworkResponseStartTime: performance.now(),
				endTime: performance.now() + 1, connection: null, encodedBodySize: 1, decodedBodySize: 1,
				contentEncoding: '', responseStatus: 200
			});
		}
		var fullEvents = 0;
		performance.onresourcetimingbufferfull = function() {
			fullEvents++;
			performance.clearResourceTimings();
		};
		synthetic('http://a/');
		synthetic('http://b/');
		checkEq(performance.getEntriesByType('resource').length, 1, 'primary buffer before event');
		setTimeout(function() {
			checkEq(fullEvents, 1, 'buffer full event count');
			var entries = performance.getEntriesByType('resource');
			checkEq(entries.length, 1, 'entries after copy');
			checkEq(entries[0].name, 'http://b/', 'secondary entry copied');
			performance.setResourceTimingBufferSize(3);
			synthetic('http://c/');
			checkEq(performance.getEntriesByType('resource').length, 2, 'size increase');
			performance.clearResourceTimings();
			checkEq(performance.getEntriesByType('resource').length, 0, 'clearResourceTimings');
		}, 0);
	`)
}

func TestResourceTimingObserverBufferedAndDroppedCount(t *testing.T) {
	r := newResourceTimingRuntime(t)
	defer r.Close()
	evalResourceScript(t, r, `(async function(){
		try {
			var internal = __ramuneWebInternal;
			function synthetic(name) {
				internal.markResourceTiming({
					name: name, startTime: 1, postRedirectStartTime: 1, finalNetworkRequestStartTime: 1,
					finalNetworkResponseStartTime: 1, endTime: 2, connection: null,
					encodedBodySize: 1, decodedBodySize: 1, contentEncoding: '', responseStatus: 200
				});
			}
			performance.clearResourceTimings();
			performance.setResourceTimingBufferSize(250);
			synthetic('http://buffered/');
			var buffered = await new Promise(function(resolve) {
				new PerformanceObserver(function(list){ resolve(list.getEntries()); }).observe({type:'resource', buffered:true});
			});
			if (buffered.length !== 1 || buffered[0].name !== 'http://buffered/') throw new Error('buffered observer entries');
			performance.setResourceTimingBufferSize(0);
			var observed = await new Promise(function(resolve) {
				new PerformanceObserver(function(list, observer, options){
					resolve({entries:list.getEntries(), dropped:options ? options.droppedEntriesCount : undefined});
				}).observe({type:'resource'});
				synthetic('http://dropped/');
			});
			if (observed.entries.length !== 1) throw new Error('unbuffered observer did not receive overflow entry');
			if (observed.dropped !== 1) throw new Error('droppedEntriesCount '+observed.dropped);
			return JSON.stringify({ok:true});
		} catch (err) { return 'ERROR:' + (err && err.message || err); }
	})()`)
}
