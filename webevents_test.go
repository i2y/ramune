package ramune_test

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

func newWebEventsRuntime(t *testing.T, opts ...ramune.Option) *ramune.Runtime {
	t.Helper()
	if len(opts) == 0 {
		opts = []ramune.Option{ramune.NodeCompat()}
	}
	r, err := ramune.New(opts...)
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	return r
}

func runWebEventsScript(t *testing.T, r *ramune.Runtime, script string) {
	t.Helper()
	prefix := `
		globalThis.__errors = [];
		function check(cond, msg) { if (!cond) __errors.push(msg); }
		function checkEq(actual, expected, msg) {
			if (!Object.is(actual, expected)) __errors.push(msg + ': expected ' + String(expected) + ', got ' + String(actual));
		}
	`
	if err := r.Exec(prefix + script); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatalf("event loop: %v", err)
	}
	v, err := r.Eval(`globalThis.__errors.join("\n")`)
	if err != nil {
		t.Fatalf("read errors: %v", err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "" {
		t.Fatalf("JS assertions failed:\n%s", s)
	}
}

func TestEventListenerOptionsAndDispatch(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var target = new EventTarget();
		var calls = [];
		function listener(ev) {
			calls.push('fn');
			checkEq(ev.currentTarget, target, 'currentTarget in listener');
			ev.preventDefault();
		}
		target.addEventListener('x', listener, { capture: true, passive: true });
		target.addEventListener('x', listener, { capture: true, passive: false });
		target.addEventListener('x', listener, true);
		var event = new Event('x', { cancelable: true });
		checkEq(target.dispatchEvent(event), true, 'passive preventDefault must be ignored');
		checkEq(calls.length, 1, 'capture duplicate listeners');
		checkEq(event.defaultPrevented, false, 'passive listener did not cancel');
		checkEq(event.currentTarget, null, 'currentTarget reset after dispatch');

		calls = [];
		target.removeEventListener('x', listener, false);
		target.dispatchEvent(new Event('x'));
		checkEq(calls.length, 1, 'removal with mismatched capture does not remove');
		target.removeEventListener('x', listener, true);
		calls = [];
		target.dispatchEvent(new Event('x'));
		checkEq(calls.length, 0, 'removal with matching capture removes');

		var onceCalls = 0;
		target.addEventListener('once', function() { onceCalls++; }, { once: true });
		target.dispatchEvent(new Event('once'));
		target.dispatchEvent(new Event('once'));
		checkEq(onceCalls, 1, 'once listener invocation count');

		var ac = new AbortController();
		var signalCalls = 0;
		target.addEventListener('sig', function() { signalCalls++; }, { signal: ac.signal });
		target.dispatchEvent(new Event('sig'));
		ac.abort();
		target.dispatchEvent(new Event('sig'));
		checkEq(signalCalls, 1, 'abort signal removes listener');
		var threw = false;
		try { target.addEventListener('sig', function() {}, { signal: null }); } catch (e) { threw = e instanceof TypeError; }
		check(threw, 'signal: null throws TypeError');

		var order = [];
		function removedDuring() { order.push('removed'); }
		target.addEventListener('mut', function() {
			order.push('first');
			target.removeEventListener('mut', removedDuring);
			target.addEventListener('mut', function() { order.push('added'); });
		});
		target.addEventListener('mut', removedDuring);
		target.dispatchEvent(new Event('mut'));
		checkEq(order.join(','), 'first', 'dispatch-time add/remove');
	`)
}

func TestEventHandlerOrderingAndObjects(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var port = new MessageChannel().port1;
		var order = [];
		port.onmessage = function() { order.push('handler1'); };
		port.addEventListener('message', function() { order.push('listener'); });
		port.onmessage = function() { order.push('handler2'); };
		port.start();
		var channel = new MessageChannel();
		// Use a second channel simply to place a message in this port's queue is not
		// possible; instead dispatch directly to check event-handler ordering.
		port.dispatchEvent(new MessageEvent('message'));
		checkEq(order.join(','), 'handler2,listener', 'event handler replacement keeps position');
		port.onmessage = 42;
		checkEq(port.onmessage, null, 'non-callable event handler becomes null');
	`)
}

func TestAbortSignalConformance(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var c = new AbortController();
		var s = c.signal;
		check(s instanceof EventTarget, 'AbortSignal extends EventTarget');
		checkEq(s.aborted, false, 'initial aborted');
		checkEq(s.reason, undefined, 'initial reason');
		var events = [];
		s.onabort = function(ev) {
			events.push('handler');
			checkEq(ev.type, 'abort', 'abort event type');
			checkEq(ev.target, s, 'abort event target');
			checkEq(ev.isTrusted, true, 'abort event trusted');
		};
		var reason = new Error('reason');
		c.abort(reason);
		checkEq(s.reason, reason, 'abort reason identity');
		c.abort(null);
		checkEq(s.reason, reason, 'second abort ignored');
		checkEq(events.length, 1, 'abort event once');
		var threw = false;
		try { s.throwIfAborted(); } catch (e) { threw = e === reason; }
		check(threw, 'throwIfAborted throws identical reason');

		var cnull = new AbortController();
		cnull.abort(null);
		checkEq(cnull.signal.reason, null, 'abort(null) keeps null');

		var c2 = new AbortController();
		var one = AbortSignal.any([c2.signal]);
		var two = AbortSignal.any([one]);
		var order = [];
		c2.signal.addEventListener('abort', function() { order.push('source'); });
		one.addEventListener('abort', function() { order.push('one'); });
		two.addEventListener('abort', function() { order.push('two'); });
		c2.abort('x');
		checkEq(order.join(','), 'source,one,two', 'dependent abort event order');
		checkEq(two.reason, 'x', 'dependent of dependent follows original source');

		var timeoutSignal = AbortSignal.timeout(1);
		check(timeoutSignal instanceof AbortSignal, 'timeout returns AbortSignal');
		checkEq(timeoutSignal.aborted, false, 'timeout not initially aborted');
		timeoutSignal.onabort = function() {
			checkEq(timeoutSignal.reason.name, 'TimeoutError', 'timeout reason name');
			check(timeoutSignal.reason instanceof DOMException, 'timeout reason is DOMException');
		};
		setTimeout(function() {}, 20);
	`)
}

func TestAbortSignalTimeoutDoesNotKeepLoopAlive(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	// The timer is far off, so the loop has nothing else to wait for: it
	// must return at once instead of running the timer.
	if err := r.Exec(`
		globalThis.aborted = false;
		var signal = AbortSignal.timeout(10000);
		signal.onabort = function() { globalThis.aborted = true; };
	`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("AbortSignal.timeout's timer kept the event loop alive by itself for %v", elapsed)
	}
	v, err := r.Eval(`globalThis.aborted`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if aborted, _ := v.Bool(); aborted {
		t.Fatal("the signal aborted before its timeout")
	}
}

func TestDOMExceptionConformance(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		checkEq(DOMException.prototype.constructor, DOMException, 'DOMException prototype constructor');
		checkEq(Object.getPrototypeOf(DOMException.prototype), Error.prototype, 'DOMException prototype chain');
		checkEq(Object.getPrototypeOf(DOMException), Function.prototype, 'DOMException constructor prototype');
		var e = new DOMException('boom', 'NotSupportedError');
		checkEq(e.name, 'NotSupportedError', 'DOMException name');
		checkEq(e.message, 'boom', 'DOMException message');
		checkEq(e.code, 9, 'DOMException code');
		checkEq(e.hasOwnProperty('name'), false, 'name is inherited');
		checkEq(e.hasOwnProperty('message'), false, 'message is inherited');
		checkEq(e.toString(), 'NotSupportedError: boom', 'Error.prototype.toString');
		check(Error.isError(e), 'DOMException is an Error');
		checkEq(DOMException.ABORT_ERR, 20, 'ABORT_ERR on constructor');
		checkEq(DOMException.prototype.DATA_CLONE_ERR, 25, 'DATA_CLONE_ERR on prototype');
		var desc = Object.getOwnPropertyDescriptor(DOMException, 'ABORT_ERR');
		check(desc && !desc.writable && desc.enumerable && !desc.configurable, 'constant descriptor');
		var wrongThis = false;
		try { Object.getOwnPropertyDescriptor(DOMException.prototype, 'message').get.call({}); } catch (err) { wrongThis = err instanceof TypeError; }
		check(wrongThis, 'message getter brand check');
	`)
}

// QuotaExceededError is the DOMException subclass that carries the quota and
// the requested amount (WebIDL), and structuredClone keeps both.
func TestQuotaExceededError(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	runWebEventsScript(t, r, `
		checkEq(Object.getPrototypeOf(QuotaExceededError), DOMException, 'constructor inherits DOMException');
		checkEq(Object.getPrototypeOf(QuotaExceededError.prototype), DOMException.prototype, 'prototype chain');
		checkEq(QuotaExceededError.length, 0, 'length');
		var e = new QuotaExceededError('full', { quota: 10, requested: 12 });
		check(e instanceof DOMException, 'instanceof DOMException');
		checkEq(e.name, 'QuotaExceededError', 'name');
		checkEq(e.message, 'full', 'message');
		checkEq(e.code, 22, 'code');
		checkEq(e.quota, 10, 'quota');
		checkEq(e.requested, 12, 'requested');
		var bare = new QuotaExceededError();
		checkEq(bare.message, '', 'default message');
		checkEq(bare.quota, null, 'quota defaults to null');
		checkEq(bare.requested, null, 'requested defaults to null');
		function errorName(fn) { try { fn(); return 'no error'; } catch (err) { return err.name; } }
		checkEq(errorName(function() { new QuotaExceededError('', { quota: -1 }); }), 'RangeError', 'negative quota');
		checkEq(errorName(function() { new QuotaExceededError('', { requested: -1 }); }), 'RangeError', 'negative requested');
		checkEq(errorName(function() { new QuotaExceededError('', { quota: 5, requested: 4 }); }), 'RangeError',
			'requested below quota');
		checkEq(errorName(function() { new QuotaExceededError('', { quota: NaN }); }), 'TypeError', 'NaN quota');
		checkEq(errorName(function() { QuotaExceededError(); }), 'TypeError', 'call without new');
		checkEq(errorName(function() {
			Object.getOwnPropertyDescriptor(QuotaExceededError.prototype, 'quota').get.call(new DOMException());
		}), 'TypeError', 'quota getter brand check');
		var copy = structuredClone(e);
		check(copy !== e && copy instanceof QuotaExceededError, 'clone is a QuotaExceededError');
		checkEq(copy.message + ':' + copy.quota + ':' + copy.requested, 'full:10:12', 'clone keeps its state');
		var partial = structuredClone(new QuotaExceededError('', { requested: 3 }));
		checkEq(partial.quota + ':' + partial.requested, 'null:3', 'clone keeps a missing quota');
		var plain = structuredClone(new DOMException('m', 'AbortError'));
		check(!(plain instanceof QuotaExceededError) && plain.name === 'AbortError' && plain.message === 'm',
			'a DOMException clones as a DOMException');
	`)
}

func TestStructuredCloneConformance(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var shared = { n: 1 };
		var input = { shared1: shared, shared2: shared };
		input.self = input;
		input.map = new Map([[shared, { x: 2 }]]);
		input.set = new Set([shared, 3]);
		input.date = new Date(1234);
		input.re = /a+b/gi;
		input.re.lastIndex = 4;
		input.buf = new Uint8Array([1, 2, 3]).buffer;
		input.u8 = new Uint8Array(input.buf, 1, 2);
		input.dv = new DataView(input.buf, 0, 2);
		input.err = new TypeError('bad', { cause: 'because' });
		input.err.stack = 'stack';
		input.dom = new DOMException('nope', 'InvalidStateError');
		var copy = structuredClone(input);
		check(copy !== input, 'clone root is copied');
		checkEq(copy.self, copy, 'cycle preserved');
		checkEq(copy.shared1, copy.shared2, 'shared reference preserved');
		check(copy.map instanceof Map && copy.map.get(copy.shared1).x === 2, 'Map cloned');
		check(copy.set instanceof Set && copy.set.has(copy.shared1) && copy.set.has(3), 'Set cloned');
		check(copy.date instanceof Date && copy.date.getTime() === 1234, 'Date cloned');
		check(copy.re instanceof RegExp && copy.re.source === 'a+b' && copy.re.flags === 'gi' && copy.re.lastIndex === 0, 'RegExp cloned');
		check(copy.buf instanceof ArrayBuffer && copy.buf.byteLength === 3 && copy.buf !== input.buf, 'ArrayBuffer cloned');
		check(copy.u8 instanceof Uint8Array && copy.u8.byteOffset === 1 && copy.u8.length === 2 && copy.u8[0] === 2, 'typed array cloned');
		check(copy.dv instanceof DataView && copy.dv.byteOffset === 0 && copy.dv.byteLength === 2, 'DataView cloned');
		check(copy.err instanceof TypeError && copy.err.message === 'bad' && copy.err.cause === 'because' && copy.err.stack === 'stack', 'Error cloned');
		check(copy.dom instanceof DOMException && copy.dom.name === 'InvalidStateError' && copy.dom.code === 11, 'DOMException cloned');

		var dataClone = false;
		try { structuredClone(function() {}); } catch (e) { dataClone = e instanceof DOMException && e.name === 'DataCloneError' && e.code === 25; }
		check(dataClone, 'function throws DataCloneError');
		dataClone = false;
		try { structuredClone(Symbol('x')); } catch (e2) { dataClone = e2 instanceof DOMException && e2.name === 'DataCloneError'; }
		check(dataClone, 'symbol throws DataCloneError');
		dataClone = false;
		try { structuredClone(new WeakMap()); } catch (e3) { dataClone = e3 instanceof DOMException && e3.name === 'DataCloneError'; }
		check(dataClone, 'WeakMap throws DataCloneError');

		var ab = new ArrayBuffer(4);
		var moved = structuredClone(ab, { transfer: [ab] });
		checkEq(ab.byteLength, 0, 'transferred buffer detached');
		checkEq(moved.byteLength, 4, 'transferred buffer length');
	`)
}

func TestMessageChannelAndPorts(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var channel = new MessageChannel();
		var seen = [];
		channel.port2.addEventListener('message', function(ev) { seen.push(ev.data); });
		channel.port1.postMessage('first');
		channel.port1.postMessage('second');
		setTimeout(function() {
			checkEq(seen.length, 0, 'addEventListener does not start port');
			channel.port2.start();
			setTimeout(function() {
				checkEq(seen.join(','), 'first,second', 'messages are tasks in order');
			}, 0);
		}, 0);

		var c2 = new MessageChannel();
		var onmessageSeen = [];
		c2.port2.onmessage = function(ev) { onmessageSeen.push(ev.data); };
		c2.port1.postMessage(1);
		setTimeout(function() {
			checkEq(onmessageSeen.join(','), '1', 'setting onmessage starts port');
		}, 0);

		var c3 = new MessageChannel();
		var transferred = new MessageChannel();
		c3.port2.onmessage = function(ev) {
			checkEq(ev.ports.length, 1, 'transferred port count');
			check(Object.isFrozen(ev.ports), 'ports array frozen');
			ev.ports[0].onmessage = function(ev2) {
				checkEq(ev2.data, 'ping', 'transferred port round trip');
			};
			transferred.port1.postMessage('ping');
		};
		c3.port1.postMessage('port', [transferred.port2]);
		var sourceError = false;
		try { c3.port1.postMessage('bad', [c3.port1]); } catch (e) { sourceError = e instanceof DOMException && e.name === 'DataCloneError'; }
		check(sourceError, 'source port in transfer list throws');
		var duplicateError = false;
		var ab = new ArrayBuffer(1);
		try { c3.port1.postMessage('bad', [ab, ab]); } catch (e2) { duplicateError = e2 instanceof DOMException && e2.name === 'DataCloneError'; }
		check(duplicateError, 'duplicate transfer throws');
	`)
}

func TestQueueMicrotaskErrorEvent(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var failure = new Error('microtask failure');
		var got = null;
		globalThis.addEventListener('error', function(ev) {
			got = ev;
			ev.preventDefault();
		});
		var argc = -1;
		queueMicrotask(function() { argc = arguments.length; }, 'ignored');
		queueMicrotask(function() { throw failure; });
		var notFunction = false;
		try { queueMicrotask(42); } catch (e) { notFunction = e instanceof TypeError; }
		check(notFunction, 'queueMicrotask non-function throws TypeError');
		setTimeout(function() {
			check(got instanceof ErrorEvent, 'throwing microtask dispatches ErrorEvent');
			checkEq(got && got.error, failure, 'ErrorEvent error identity');
			checkEq(argc, 0, 'microtask callback receives no arguments');
		}, 0);
	`)
}

// reportError reports as HTML's "report an exception" does: the error
// event's message and location come from the exception without running its
// getters, a value without a location gets the caller's, and an exception
// reported while an error event is being dispatched goes to the console.
func TestReportErrorAsHTML(t *testing.T) {
	var stderr bytes.Buffer
	r := newWebEventsRuntime(t, ramune.WithWinterTC(), ramune.WithStderr(&stderr))
	defer r.Close()
	const url = "https://example.test/page.js"
	script := `
		globalThis.__errors = [];
		function check(cond, msg) { if (!cond) __errors.push(msg); }
		function checkEq(actual, expected, msg) {
			if (!Object.is(actual, expected)) __errors.push(msg + ': expected ' + String(expected) + ', got ' + String(actual));
		}
		var events = [];
		function record(e) { events.push(e); e.preventDefault(); }
		addEventListener('error', record);
		var invoked = false;
		var withGetters = {
			get name() { invoked = true; return 'N'; },
			get message() { invoked = true; return 'M'; },
			toString: function () { invoked = true; return 'S'; }
		};
		var named = new Error('x');
		Object.defineProperty(named, 'name', { get: function () { invoked = true; return 'N'; } });
		reportError(1);
		reportError(undefined);
		reportError(new TypeError());
		reportError(new Error('boom'));
		reportError(new DOMException('m', 'AbortError'));
		reportError(withGetters);
		reportError(Symbol('s'));
		reportError(named);
		var revoked = Proxy.revocable({}, {});
		revoked.revoke();
		reportError(revoked.proxy);
		check(!invoked, 'reportError ran a getter or toString');
		var messages = events.map(function (e) { return e.message; });
		checkEq(messages.join('|'), '1|undefined|TypeError|Error: boom|AbortError: m|[object Object]|Symbol(s)|Error: x|[object Object]', 'messages');
		checkEq(events[0].filename, '` + url + `', 'caller filename');
		checkEq(events[0].lineno, 18, 'caller line');
		check(events[0].colno > 0, 'caller column');
		checkEq(events[1].error, undefined, 'error of reportError(undefined)');
		checkEq(events[3].filename, '` + url + `', 'error filename');
		check(events[3].lineno === 21 && events[3].colno > 0, 'error location ' + events[3].lineno + ':' + events[3].colno);
		removeEventListener('error', record);
		var dispatched = 0;
		addEventListener('error', function (e) {
			dispatched++;
			reportError('nested');
			e.preventDefault();
		});
		reportError('outer');
		checkEq(dispatched, 1, 'error events while in error reporting mode');

		checkEq(new ErrorEvent('error').error, undefined, 'initial error');
		checkEq(new ErrorEvent('error', { error: null }).error, null, 'error null');
		checkEq(new ErrorEvent('error', { error: undefined }).error, undefined, 'error undefined');
		checkEq(new ErrorEvent('error', { lineno: -1 }).lineno, 4294967295, 'lineno as unsigned long');
		checkEq(new ErrorEvent('error', { colno: 4294967301 }).colno, 5, 'colno as unsigned long');
		checkEq(new ErrorEvent('error', { filename: 'a\ud800' }).filename, 'a�', 'filename as USVString');
		var order = [];
		new ErrorEvent('error', new Proxy({}, { get: function (target, key) { if (typeof key === 'string') order.push(key); return undefined; } }));
		checkEq(order.join(), 'bubbles,cancelable,composed,colno,error,filename,lineno,message', 'dictionary order');
	`
	if err := ramune.ExecNamed(r, script, url); err != nil {
		t.Fatalf("exec: %v", err)
	}
	v, err := r.Eval(`globalThis.__errors.join("\n")`)
	if err != nil {
		t.Fatalf("read errors: %v", err)
	}
	defer v.Close()
	if s, _ := v.GoString(); s != "" {
		t.Fatalf("JS assertions failed:\n%s", s)
	}
	if !strings.Contains(stderr.String(), "Uncaught nested") {
		t.Fatalf("the nested report is not on the console: %q", stderr.String())
	}
}

func TestWebIDLShape(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		[
			['Event', Event], ['EventTarget', EventTarget], ['CustomEvent', CustomEvent],
			['AbortController', AbortController], ['AbortSignal', AbortSignal], ['DOMException', DOMException],
			['ErrorEvent', ErrorEvent], ['PromiseRejectionEvent', PromiseRejectionEvent],
			['MessageEvent', MessageEvent], ['MessageChannel', MessageChannel], ['MessagePort', MessagePort]
		].forEach(function(pair) {
			var name = pair[0], ctor = pair[1];
			checkEq(ctor.name, name, name + ' constructor name');
			var tag = Object.getOwnPropertyDescriptor(ctor.prototype, Symbol.toStringTag);
			check(tag && tag.value === name && !tag.writable && !tag.enumerable && tag.configurable, name + ' toStringTag descriptor');
			var globalDesc = Object.getOwnPropertyDescriptor(globalThis, name);
			check(globalDesc && globalDesc.writable && !globalDesc.enumerable && globalDesc.configurable, name + ' global descriptor');
			var called = false;
			try { ctor(); } catch (e) { called = e instanceof TypeError; }
			check(called, name + ' requires new');
		});
		checkEq(Event.length, 1, 'Event constructor length');
		checkEq(EventTarget.length, 0, 'EventTarget constructor length');
		checkEq(EventTarget.prototype.addEventListener.length, 2, 'addEventListener length');
		var methodDesc = Object.getOwnPropertyDescriptor(EventTarget.prototype, 'addEventListener');
		check(methodDesc && methodDesc.writable && methodDesc.enumerable && methodDesc.configurable, 'method descriptor');
		var wrong = false;
		try { EventTarget.prototype.addEventListener.call({}, 'x', function() {}); } catch (e) { wrong = e instanceof TypeError; }
		check(wrong, 'EventTarget method wrong this TypeError');
	`)
}

func TestWebEventsInstalledWithWinterTCOnly(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	runWebEventsScript(t, r, `
		var c = new AbortController();
		var called = false;
		c.signal.onabort = function(ev) { called = ev instanceof Event; };
		c.abort();
		check(called, 'AbortSignal available with WithWinterTC alone');
		check(typeof structuredClone === 'function', 'structuredClone available with WithWinterTC alone');
		check(typeof MessageChannel === 'function', 'MessageChannel available with WithWinterTC alone');
	`)
}

// HTML's event handler processing: the global onerror gets the five error
// arguments and returning true cancels the error event; any other handler
// cancels its event by returning false.
func TestEventHandlerReturnValues(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var failure = new TypeError('boom');
		var args = null;
		globalThis.onerror = function(message, filename, lineno, colno, error) {
			args = [typeof message, typeof filename, typeof lineno, typeof colno, error === failure];
			return true;
		};
		var event = new ErrorEvent('error', { message: 'm', error: failure, cancelable: true });
		checkEq(dispatchEvent(event), false, 'onerror returning true cancels');
		checkEq(args && args.join(','), 'string,string,number,number,true', 'onerror arguments');
		globalThis.onerror = function() { return false; };
		checkEq(dispatchEvent(new ErrorEvent('error', { cancelable: true })), true, 'onerror returning false does not cancel');
		globalThis.onerror = null;

		var target = new AbortController().signal;
		target.onabort = function(ev) { return false; };
		checkEq(target.dispatchEvent(new Event('abort', { cancelable: true })), false, 'handler returning false cancels');
		target.onabort = function(ev) { return true; };
		checkEq(target.dispatchEvent(new Event('abort', { cancelable: true })), true, 'handler returning true does not cancel');
	`)
}

// At the target, capturing listeners run before the others, and
// stopPropagation() during the capturing pass skips the rest.
func TestEventTargetCaptureOrder(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var target = new EventTarget(), order = [];
		target.addEventListener('x', function() { order.push('bubble1'); });
		target.addEventListener('x', function() { order.push('capture'); }, true);
		target.addEventListener('x', function() { order.push('bubble2'); });
		target.dispatchEvent(new Event('x'));
		checkEq(order.join(','), 'capture,bubble1,bubble2', 'capture listeners first');

		var stopped = new EventTarget(), seen = [];
		stopped.addEventListener('y', function() { seen.push('bubble'); });
		stopped.addEventListener('y', function(ev) { seen.push('capture'); ev.stopPropagation(); }, { capture: true });
		stopped.addEventListener('y', function() { seen.push('capture2'); }, { capture: true });
		stopped.dispatchEvent(new Event('y'));
		checkEq(seen.join(','), 'capture,capture2', 'stopPropagation in the capturing pass');
	`)
}

// A listener added with { signal } is removed by the signal's abort steps,
// which run before the signal's own abort listeners.
func TestAbortSignalAbortStepsOrder(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var c = new AbortController(), target = new EventTarget(), calls = 0;
		c.signal.addEventListener('abort', function() { target.dispatchEvent(new Event('x')); });
		target.addEventListener('x', function() { calls++; }, { signal: c.signal });
		c.abort();
		checkEq(calls, 0, 'listener removed before abort listeners run');

		var a = new AbortController(), b = new AbortController();
		var inner = AbortSignal.any([a.signal]);
		var outer = AbortSignal.any([inner, b.signal]);
		var log = [];
		a.signal.addEventListener('abort', function() { log.push('a:' + inner.aborted + outer.aborted); });
		inner.addEventListener('abort', function() { log.push('inner'); });
		outer.addEventListener('abort', function() { log.push('outer'); });
		var reason = new Error('why');
		a.abort(reason);
		checkEq(log.join(','), 'a:truetrue,inner,outer', 'dependents aborted before any abort event');
		checkEq(outer.reason, reason, 'dependent reason');
		b.abort();
		checkEq(outer.reason, reason, 'already aborted dependent keeps its reason');

		var done = AbortSignal.any([AbortSignal.abort('r'), new AbortController().signal]);
		checkEq(done.aborted && done.reason, 'r', 'any() of an aborted signal is aborted');
	`)
}

func TestStructuredCloneKeysAndViews(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var parsed = JSON.parse('{"__proto__": {"x": 1}, "y": 2}');
		var copy = structuredClone(parsed);
		checkEq(Object.getPrototypeOf(copy), Object.prototype, '__proto__ key does not set the prototype');
		check(Object.prototype.hasOwnProperty.call(copy, '__proto__'), '__proto__ is an own property');
		checkEq(copy.x, undefined, 'no inherited x');
		checkEq(copy['__proto__'].x, 1, '__proto__ value cloned');

		class Sub extends Uint8Array {}
		var view = new Sub([1, 2, 3]);
		view.constructor = Float64Array;
		var cloned = structuredClone(view);
		check(!(cloned instanceof Sub) && cloned instanceof Uint8Array, 'typed array cloned as its base type');
		checkEq(Array.from(cloned).join(','), '1,2,3', 'typed array contents');

		var buffer = new ArrayBuffer(8);
		buffer.transfer();
		var detached = '';
		try { structuredClone(buffer); } catch (e) { detached = e.name; }
		checkEq(detached, 'DataCloneError', 'detached buffer');
		var stamp = new Event('t').timeStamp;
		check(Math.abs(stamp - performance.now()) < 10000, 'Event timeStamp is relative to the time origin');
	`)
}

// Serialization comes before the transfer, as StructuredSerializeWithTransfer
// orders them: a view over a transferred buffer keeps its geometry, a view
// out of bounds is a DataCloneError, a view that tracks its buffer's length
// still does in the clone, and a failed serialization transfers nothing.
func TestStructuredCloneTransferAndViewGeometry(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		function errorName(fn) { try { fn(); return 'no error'; } catch (e) { return e.name; } }
		var source = new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8]);
		var view = new Uint16Array(source.buffer, 2, 2);
		var moved = structuredClone(view, { transfer: [view.buffer] });
		checkEq(source.buffer.byteLength, 0, 'the buffer is detached');
		checkEq(moved.byteOffset + ':' + moved.length + ':' + moved.buffer.byteLength, '2:2:8', 'the view keeps its geometry');
		checkEq(Array.from(new Uint8Array(moved.buffer)).join(), '1,2,3,4,5,6,7,8', 'the contents move');

		var seen = new ArrayBuffer(4), sawAttached = false;
		structuredClone({ get a() { sawAttached = seen.byteLength === 4; return 1; }, b: seen }, { transfer: [seen] });
		check(sawAttached, 'getters run before the transfer');
		var kept = new ArrayBuffer(4);
		checkEq(errorName(function() { structuredClone({ f: function() {}, b: kept }, { transfer: [kept] }); }), 'DataCloneError',
			'a function is not serializable');
		checkEq(kept.byteLength, 4, 'nothing is transferred when serialization throws');
		var channel = new MessageChannel();
		checkEq(errorName(function() { structuredClone(Symbol(), { transfer: [channel.port1] }); }), 'DataCloneError',
			'a symbol is not serializable');
		check(structuredClone(null, { transfer: [channel.port1] }) === null, 'the port is still transferable');

		var resizable = new ArrayBuffer(16, { maxByteLength: 64 });
		var outOfBounds = new Uint8Array(resizable, 8);
		resizable.resize(4);
		checkEq(errorName(function() { structuredClone(outOfBounds); }), 'DataCloneError', 'a typed array out of bounds');
		var fixedView = new DataView(resizable, 0, 4);
		resizable.resize(2);
		checkEq(errorName(function() { structuredClone(fixedView); }), 'DataCloneError', 'a DataView out of bounds');

		resizable.resize(16);
		new Uint8Array(resizable).set([9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 1, 2, 3, 4, 5, 6]);
		var tracking = structuredClone(new Uint16Array(resizable, 4));
		var fixedToEnd = structuredClone(new Uint16Array(resizable, 4, 6));
		tracking.buffer.resize(32);
		fixedToEnd.buffer.resize(32);
		checkEq(tracking.length + ':' + fixedToEnd.length, '14:6', 'only a view that tracks the length does in the clone');
		checkEq(Array.from(new Uint8Array(resizable)).join(), '9,8,7,6,5,4,3,2,1,0,1,2,3,4,5,6', 'the source is unchanged');

		var full = new ArrayBuffer(8, { maxByteLength: 8 });
		new Uint8Array(full).set([1, 2, 3, 4, 5, 6, 7, 8]);
		var fullTracking = structuredClone(new DataView(full, 2));
		var fullFixed = structuredClone(new DataView(full, 2, 6));
		fullTracking.buffer.resize(4);
		fullFixed.buffer.resize(4);
		checkEq(fullTracking.byteLength, 2, 'a tracking view of a buffer at its maximum length');
		checkEq(errorName(function() { return fullFixed.getUint8(0); }), 'TypeError', 'a fixed view of a buffer at its maximum length');
		checkEq(Array.from(new Uint8Array(full)).join() + ':' + full.byteLength, '1,2,3,4,5,6,7,8:8', 'the full buffer is unchanged');
	`)
}

// The web platform layer comes with NodeCompat, WinterTC or fetch; a bare
// runtime stays a plain JavaScript engine.
func TestWebEventsNotInstalledInBareRuntime(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithStdout(io.Discard))
	defer r.Close()
	v, err := r.Eval(`[typeof EventTarget, typeof AbortController, typeof structuredClone, typeof URL].join(',')`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if got, _ := v.GoString(); got != "undefined,undefined,undefined,undefined" {
		t.Fatalf("got %s", got)
	}
}

// HTML "notify about rejected promises": a promise rejected without a handler
// fires unhandledrejection on the global once the microtask queue is empty,
// and a rejection that no listener cancels is reported to the console.
func TestUnhandledRejectionEvent(t *testing.T) {
	var stderr bytes.Buffer
	r := newWebEventsRuntime(t, ramune.NodeCompat(), ramune.WithStderr(&stderr))
	defer r.Close()
	runWebEventsScript(t, r, `
		var seen = [];
		globalThis.addEventListener('unhandledrejection', function(ev) {
			seen.push(String(ev.reason) + ':' + (ev instanceof PromiseRejectionEvent) + ':' + ev.cancelable + ':' + (ev.promise instanceof Promise));
			if (ev.reason === 'quiet') ev.preventDefault();
		});
		var handled = Promise.reject('handled');
		handled.catch(function() {});
		Promise.reject('quiet');
		Promise.reject('loud');
		(async function() { throw new Error('async'); })();
		new Promise(function(_, reject) { setTimeout(function() { reject('later'); }, 0); });
		// The event for 'later' fires in a task that the microtask checkpoint
		// after its timer queues. A timer due in the same turn runs first (the
		// first turn's tasks can outlast 20 ms on a slow machine), so the check
		// waits for the event.
		var deadline = Date.now() + 5000;
		setTimeout(function verify() {
			if (seen.length < 4 && Date.now() < deadline) {
				setTimeout(verify, 5);
				return;
			}
			checkEq(seen.join(','), 'quiet:true:true:true,loud:true:true:true,Error: async:true:true:true,later:true:true:true', 'unhandledrejection events');
		}, 20);
	`)
	out := stderr.String()
	if !strings.Contains(out, "Uncaught (in promise) loud") || strings.Contains(out, "quiet") || strings.Contains(out, "handled") {
		t.Fatalf("console report: %q", out)
	}
}

func TestUnhandledRejectionHandlerAttribute(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithWinterTC(), ramune.WithStderr(io.Discard))
	defer r.Close()
	runWebEventsScript(t, r, `
		var reasons = [];
		globalThis.onunhandledrejection = function(ev) { reasons.push(ev.reason); return false; };
		Promise.reject(1);
		Promise.reject(2).then(function() {});
		setTimeout(function() { checkEq(reasons.join(','), '1,2', 'onunhandledrejection'); }, 20);
	`)
}

// An event a task of the platform's fires runs the microtasks each listener
// queues before the next listener, as a browser does when a listener is the
// only script running. dispatchEvent() runs inside script, so its listeners
// run first.
func TestMicrotasksRunBetweenListenersOfPlatformEvents(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	runWebEventsScript(t, r, `
		function listen(target, type, log) {
			target.addEventListener(type, function() {
				log.push('listener 1');
				Promise.resolve().then(function() { log.push('microtask'); });
			});
			target.addEventListener(type, function() { log.push('listener 2'); });
		}
		var port = [], timeout = [], rejection = [], sync = [];

		var channel = new MessageChannel();
		listen(channel.port2, 'message', port);
		channel.port2.start();
		channel.port1.postMessage('x');

		listen(AbortSignal.timeout(1), 'abort', timeout);

		listen(globalThis, 'unhandledrejection', rejection);
		globalThis.addEventListener('unhandledrejection', function(e) { e.preventDefault(); });
		Promise.reject(new Error('unhandled'));

		var target = new EventTarget();
		listen(target, 'x', sync);
		target.dispatchEvent(new Event('x'));
		sync.push('after dispatchEvent');

		setTimeout(function() {
			checkEq(port.join(', '), 'listener 1, microtask, listener 2', 'MessagePort message');
			checkEq(timeout.join(', '), 'listener 1, microtask, listener 2', 'AbortSignal.timeout() abort');
			checkEq(rejection.join(', '), 'listener 1, microtask, listener 2', 'unhandledrejection');
			checkEq(sync.join(', '), 'listener 1, listener 2, after dispatchEvent, microtask', 'dispatchEvent()');
		}, 30);
	`)
}

// AbortSignal.timeout() takes an [EnforceRange] unsigned long long, not the
// long of setTimeout: a delay past 2^31 ms waits rather than wrapping to 0.
func TestAbortSignalTimeoutRange(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	runWebEventsScript(t, r, `
		var far = AbortSignal.timeout(Math.pow(2, 32));
		var near = AbortSignal.timeout(-0.5);
		var threw = null;
		try { AbortSignal.timeout(Math.pow(2, 53)); } catch (e) { threw = e; }
		check(threw instanceof TypeError, 'a delay past 2^53 - 1 throws a TypeError');
		threw = null;
		try { AbortSignal.timeout(Infinity); } catch (e) { threw = e; }
		check(threw instanceof TypeError, 'an infinite delay throws a TypeError');
		setTimeout(function() {
			checkEq(far.aborted, false, 'a delay of 2^32 ms has not passed');
			checkEq(near.aborted, true, 'a delay of -0.5 is 0');
		}, 20);
	`)
}

func TestBroadcastChannel(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	runWebEventsScript(t, r, `
		var names = 'abcdo';
		var channels = ['room', 'room', 'room', 'room', 'elsewhere'].map(function(name) { return new BroadcastChannel(name); });
		var a = channels[0], b = channels[1], c = channels[2];
		var log = [];
		channels.forEach(function(channel, i) {
			channel.onmessage = function(e) {
				log.push(names[i] + ':' + e.data.text);
				check(e instanceof MessageEvent, 'a MessageEvent');
				checkEq(e.origin, 'null', 'the origin of an environment without one');
				checkEq(e.source, null, 'source');
				e.data.text = 'changed by ' + names[i];
			};
		});
		a.postMessage({ text: 'from a' });
		c.postMessage({ text: 'from c' });
		b.close();
		checkEq(b.name, 'room', 'name');

		var threw = null;
		try { b.postMessage('x'); } catch (e) { threw = e; }
		check(threw instanceof DOMException && threw.name === 'InvalidStateError', 'postMessage after close throws InvalidStateError');
		threw = null;
		try { a.postMessage(Symbol()); } catch (e) { threw = e; }
		check(threw instanceof DOMException && threw.name === 'DataCloneError', 'an uncloneable message throws DataCloneError');
		threw = null;
		try { BroadcastChannel('x'); } catch (e) { threw = e; }
		check(threw instanceof TypeError, 'the constructor needs new');
		checkEq(new BroadcastChannel(null).name, 'null', 'the name is a DOMString');

		setTimeout(function() {
			// b was closed before its tasks ran, and each destination
			// deserializes a message of its own: c's change does not reach d.
			checkEq(log.join(', '), 'c:from a, d:from a, a:from c, d:from c', 'delivery');
			channels.forEach(function(channel) { channel.close(); });
		}, 10);
	`)
}
