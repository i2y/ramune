package ramune_test

import (
	"testing"
)

// TestProcessEmitWarning checks process.emitWarning against Node's: the
// 'warning' event on the next tick, the Error it carries, and the default
// listener's "(node:PID) [CODE] Type: message" line, which goes to the
// console's error method as Node's internal/console/global does.
func TestProcessEmitWarning(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()
	got := mustEvalAsyncString(t, r, `(async function() {
		var printed = [];
		console.error = function(message) { printed.push(message); };
		var events = [];
		process.on('warning', function(w) {
			events.push([w instanceof Error, w.name, w.code, w.message, w.detail].join('|'));
		});
		process.emitWarning('plain');
		process.emitWarning('typed', 'CustomWarning', 'C1');
		process.emitWarning('opts', { type: 'OptWarning', code: 'C2', detail: 'more' });
		var own = new Error('own');
		own.name = 'OwnWarning';
		process.emitWarning(own);
		var syncEvents = events.length;
		var badType;
		try { process.emitWarning(123); } catch (e) { badType = e.name + ' ' + e.code; }
		process.noDeprecation = true;
		process.emitWarning('dropped', 'DeprecationWarning', 'DEP0001');
		process.noDeprecation = false;
		Buffer(1);
		Buffer(1);
		await new Promise(function(resolve) { setTimeout(resolve, 0); });
		var pid = '(node:' + process.pid + ') ';
		var expectedPrinted = [
			pid + 'Warning: plain',
			pid + '[C1] CustomWarning: typed',
			pid + '[C2] OptWarning: opts\nmore',
			pid + 'OwnWarning: own',
			pid + '[DEP0005] DeprecationWarning: Buffer() is deprecated due to security and usability issues. Please use the Buffer.alloc(), Buffer.allocUnsafe(), or Buffer.from() methods instead.'
		];
		var expectedEvents = [
			'true|Warning||plain|',
			'true|CustomWarning|C1|typed|',
			'true|OptWarning|C2|opts|more',
			'true|OwnWarning||own|',
			'true|DeprecationWarning|DEP0005|Buffer() is deprecated due to security and usability issues. Please use the Buffer.alloc(), Buffer.allocUnsafe(), or Buffer.from() methods instead.|'
		];
		if (syncEvents !== 0) return 'emitted synchronously';
		if (badType !== 'TypeError ERR_INVALID_ARG_TYPE') return 'non-string warning: ' + badType;
		if (JSON.stringify(printed) !== JSON.stringify(expectedPrinted)) return 'printed ' + JSON.stringify(printed);
		if (JSON.stringify(events) !== JSON.stringify(expectedEvents)) return 'events ' + JSON.stringify(events);
		if (process.emitWarning.length !== 4) return 'emitWarning.length ' + process.emitWarning.length;
		return 'ok';
	})()`)
	if got != "ok" {
		t.Fatal(got)
	}
}

// TestProcessEmitWarningNoWarnings checks that NODE_NO_WARNINGS=1 leaves out
// the default listener only: the event still reaches the script's listeners.
func TestProcessEmitWarningNoWarnings(t *testing.T) {
	t.Setenv("NODE_NO_WARNINGS", "1")
	r := newNodeTimerRuntime(t)
	defer r.Close()
	got := mustEvalAsyncString(t, r, `(async function() {
		if (process.listenerCount('warning') !== 0) return 'default listener installed';
		var printed = 0, seen = 0;
		console.error = function() { printed++; };
		process.on('warning', function() { seen++; });
		process.emitWarning('quiet');
		await new Promise(function(resolve) { setTimeout(resolve, 0); });
		return seen === 1 && printed === 0 ? 'ok' : 'seen ' + seen + ', printed ' + printed;
	})()`)
	if got != "ok" {
		t.Fatal(got)
	}
}

// TestProcessNextTickArguments checks that process.nextTick passes the extra
// arguments, calls the callback with an undefined this, and rejects what is
// not a function with Node's error.
func TestProcessNextTickArguments(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()
	got := mustEvalAsyncString(t, r, `(async function() {
		var calls = [];
		process.nextTick(function() { 'use strict'; calls.push('none ' + arguments.length + ' ' + (this === undefined)); });
		process.nextTick(function(a) { 'use strict'; calls.push('one ' + a); }, 1);
		process.nextTick(function(a, b, c, d, e) { 'use strict'; calls.push('five ' + [a, b, c, d, e].join(',') + ' ' + (this === undefined)); }, 1, 2, 3, 4, 5);
		var error;
		try { process.nextTick('x'); } catch (e) { error = e.name + ' ' + e.code + ' ' + e.message; }
		await new Promise(function(resolve) { setTimeout(resolve, 0); });
		var expected = ['none 0 true', 'one 1', 'five 1,2,3,4,5 true'];
		if (JSON.stringify(calls) !== JSON.stringify(expected)) return 'calls ' + JSON.stringify(calls);
		if (error !== 'TypeError ERR_INVALID_ARG_TYPE The "callback" argument must be of type function. Received type string (\'x\')') return 'error ' + error;
		return 'ok';
	})()`)
	if got != "ok" {
		t.Fatal(got)
	}
}
