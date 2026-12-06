package ramune_test

import (
	"testing"

	"github.com/i2y/ramune"
)

// WithWinterTC alone provides High Resolution Time's Performance, with the
// WebIDL shape of its interface and of the performance attribute.
func TestPerformanceInterface(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	runWebEventsScript(t, r, `
		check(performance instanceof Performance, 'performance is a Performance');
		check(performance instanceof EventTarget, 'Performance inherits EventTarget');
		checkEq(Object.getPrototypeOf(Performance), EventTarget, 'Performance interface object inherits EventTarget');
		function errorName(fn) { try { fn(); return 'no error'; } catch (e) { return e.name; } }
		checkEq(errorName(function() { new Performance(); }), 'TypeError', 'Performance is not constructible');
		checkEq(errorName(function() { Performance(); }), 'TypeError', 'Performance cannot be called');
		checkEq(errorName(function() { new PerformanceEntry(); }), 'TypeError', 'PerformanceEntry is not constructible');
		checkEq(errorName(function() { new PerformanceMeasure(); }), 'TypeError', 'PerformanceMeasure is not constructible');
		checkEq(errorName(function() { Performance.prototype.now.call({}); }), 'TypeError', 'now() brand check');
		checkEq(Performance.prototype.now.name, 'now', 'now() name');
		checkEq(Performance.prototype.measure.length, 1, 'measure() length');
		checkEq(PerformanceMark.length, 1, 'PerformanceMark length');
		var timeOrigin = Object.getOwnPropertyDescriptor(Performance.prototype, 'timeOrigin');
		check(timeOrigin && typeof timeOrigin.get === 'function' && timeOrigin.enumerable, 'timeOrigin is an accessor on the prototype');
		check(!Object.prototype.hasOwnProperty.call(performance, 'mark'), 'mark is not an own property');
		checkEq(Object.prototype.toString.call(performance), '[object Performance]', 'toStringTag');
		checkEq(JSON.stringify(performance.toJSON()), JSON.stringify({ timeOrigin: performance.timeOrigin }), 'toJSON');
		check(Math.abs(performance.timeOrigin + performance.now() - Date.now()) < 1000, 'timeOrigin is a Unix time');
		var last = performance.now(), monotonic = true, coarse = true;
		for (var i = 0; i < 2000; i++) {
			var t = performance.now();
			if (t < last) monotonic = false;
			if (Math.abs(t * 100 - Math.round(t * 100)) > 1e-6) coarse = false;
			last = t;
		}
		check(monotonic, 'performance.now() does not go back');
		check(coarse, 'performance.now() is coarsened to 10 microseconds');
		var stamp = new Event('x').timeStamp;
		check(stamp >= 0 && stamp <= performance.now(), 'Event timeStamp reads the same clock');
		var descriptor = Object.getOwnPropertyDescriptor(globalThis, 'performance');
		check(descriptor.get && descriptor.set && descriptor.enumerable && descriptor.configurable, 'performance attribute');
		var types = PerformanceObserver.supportedEntryTypes;
		checkEq(types.join(), 'mark,measure,resource', 'supportedEntryTypes');
		check(Object.isFrozen(types) && types === PerformanceObserver.supportedEntryTypes, 'supportedEntryTypes is the same frozen array');
		globalThis.performance = 7;
		checkEq(performance, 7, 'performance is replaceable');
	`)
}

// User Timing: marks, measures, the entry buffer and its filters.
func TestUserTiming(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	runWebEventsScript(t, r, `
		function errorName(fn) { try { fn(); return 'no error'; } catch (e) { return e.name; } }
		var a = performance.mark('a', { startTime: 10, detail: { n: 1 } });
		check(a instanceof PerformanceMark && a instanceof PerformanceEntry, 'mark() returns a PerformanceMark');
		checkEq(a.name + ':' + a.entryType + ':' + a.startTime + ':' + a.duration, 'a:mark:10:0', 'mark attributes');
		checkEq(a.detail.n, 1, 'mark detail');
		check(a.detail === a.detail, 'detail is kept');
		var detail = { n: 2 };
		check(performance.mark('d', { detail: detail }).detail !== detail, 'detail is cloned');
		checkEq(performance.mark('plain').detail, null, 'detail defaults to null');
		checkEq(errorName(function() { performance.mark('x', { startTime: -1 }); }), 'TypeError', 'negative startTime');
		checkEq(errorName(function() { performance.mark('x', 5); }), 'TypeError', 'options that are not a dictionary');
		checkEq(errorName(function() { performance.mark('x', { detail: Symbol() }); }), 'DataCloneError', 'detail that cannot be cloned');
		checkEq(errorName(function() { performance.mark(); }), 'TypeError', 'mark() needs a name');
		new PerformanceMark('constructed');
		checkEq(performance.getEntriesByName('constructed').length, 0, 'a constructed mark is not in the timeline');
		performance.mark('b', { startTime: 30 });

		var m = performance.measure('ab', 'a', 'b');
		checkEq(m.entryType + ':' + m.startTime + ':' + m.duration + ':' + m.detail, 'measure:10:20:null', 'measure between marks');
		checkEq(performance.measure('from-zero', undefined, 'b').startTime, 0, 'measure from the time origin');
		var options = performance.measure('options', { start: 5, end: 'b', detail: [1] });
		checkEq(options.startTime + ':' + options.duration + ':' + options.detail[0], '5:25:1', 'measure options');
		var byDuration = performance.measure('duration', { duration: 4, end: 10 });
		checkEq(byDuration.startTime + ':' + byDuration.duration, '6:4', 'measure from end and duration');
		checkEq(errorName(function() { performance.measure('x', { start: 1 }, 'b'); }), 'TypeError', 'options with an end mark');
		checkEq(errorName(function() { performance.measure('x', { detail: 1 }); }), 'TypeError', 'options without start or end');
		checkEq(errorName(function() { performance.measure('x', { start: 1, duration: 1, end: 3 }); }), 'TypeError',
			'start, duration and end');
		checkEq(errorName(function() { performance.measure('x', 'missing'); }), 'SyntaxError', 'a mark that does not exist');
		checkEq(errorName(function() { performance.measure('x', 'navigationStart'); }), 'TypeError',
			'navigation timing is only a Window');
		checkEq(errorName(function() { performance.measure('x', { start: -1 }); }), 'TypeError', 'negative start');

		var startTimes = performance.getEntries().map(function(e) { return e.startTime; });
		check(startTimes.every(function(t, i) { return i === 0 || startTimes[i - 1] <= t; }), 'getEntries() is in startTime order');
		checkEq(performance.getEntriesByType('mark').every(function(e) { return e.entryType === 'mark'; }), true, 'getEntriesByType');
		checkEq(performance.getEntriesByType('MARK').length, 0, 'entry types are case-sensitive');
		checkEq(performance.getEntriesByName('a').length, 1, 'getEntriesByName');
		checkEq(performance.getEntriesByName('a', 'measure').length, 0, 'getEntriesByName with a type');
		checkEq(JSON.stringify(Object.keys(a.toJSON())), '["name","entryType","startTime","duration","navigationId"]', 'entry toJSON');

		performance.mark('a', { startTime: 50 });
		checkEq(performance.measure('latest', 'a').startTime, 50, 'the most recent mark of a name');
		performance.clearMarks('a');
		checkEq(performance.getEntriesByName('a').length + ':' + performance.getEntriesByName('b').length, '0:1', 'clearMarks(name)');
		performance.clearMarks();
		performance.clearMeasures('ab');
		checkEq(performance.getEntriesByType('mark').length + ':' + performance.getEntriesByName('ab').length, '0:0',
			'clearMarks() and clearMeasures(name)');
		check(performance.getEntriesByType('measure').length > 0, 'other measures stay');
		performance.clearMeasures();
		checkEq(performance.getEntries().length, 0, 'clearMeasures()');
	`)
}

// PerformanceObserver delivers entries in a task after the script that made
// them, and only the first callback of an observation gets a dropped entries
// count.
func TestPerformanceObserver(t *testing.T) {
	r := newWebEventsRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	runWebEventsScript(t, r, `
		function errorName(fn) { try { fn(); return 'no error'; } catch (e) { return e.name; } }
		// Removed by the last step, so a step that never runs fails the test.
		__errors.push('the observers did not finish');
		var errors = [];
		addEventListener('error', function(e) { errors.push(e.error && e.error.message); e.preventDefault(); });
		// Registered first, so it is notified before the others.
		new PerformanceObserver(function() { throw new Error('observer failed'); }).observe({ type: 'measure' });

		var calls = [], unexpected = [];
		var observer = new PerformanceObserver(function(list, obs, options) {
			calls.push({
				self: this === observer && obs === observer && list instanceof PerformanceObserverEntryList,
				names: list.getEntries().map(function(e) { return e.name; }).sort().join(),
				marks: list.getEntriesByType('mark').length,
				dropped: options.droppedEntriesCount
			});
			if (calls.length === 1) secondBatch();
		});
		observer.observe({ entryTypes: ['mark', 'measure'] });
		performance.mark('one');
		performance.mark('two');
		performance.measure('both', 'one', 'two');
		checkEq(calls.length, 0, 'the callback runs in a later task');

		var dropped = new PerformanceObserver(function() { unexpected.push('disconnected observer'); });
		dropped.observe({ type: 'mark' });
		performance.mark('three');
		dropped.disconnect();

		var taken = new PerformanceObserver(function() { unexpected.push('observer whose records were taken'); });
		taken.observe({ type: 'mark' });
		performance.mark('four');
		checkEq(taken.takeRecords().map(function(e) { return e.name; }).join(), 'four', 'takeRecords()');
		taken.disconnect();

		checkEq(errorName(function() { observer.observe({}); }), 'TypeError', 'observe() needs entryTypes or type');
		checkEq(errorName(function() { observer.observe({ entryTypes: ['mark'], type: 'mark' }); }), 'TypeError',
			'entryTypes and type');
		checkEq(errorName(function() { observer.observe({ entryTypes: 'mark' }); }), 'TypeError', 'entryTypes must be a sequence');
		checkEq(errorName(function() { observer.observe({ type: 'mark' }); }), 'InvalidModificationError',
			'an entryTypes observer cannot observe a type');
		checkEq(errorName(function() { new PerformanceObserver({}); }), 'TypeError', 'the callback must be a function');

		function secondBatch() {
			var first = calls[0];
			check(first.self, 'the callback gets the entry list and the observer, as this too');
			checkEq(first.names, 'both,four,one,three,two', 'every observed entry');
			checkEq(first.marks, 4, 'getEntriesByType on the entry list');
			checkEq(first.dropped, 0, 'the first callback gets the dropped entries count');
			checkEq(errors.join(), 'observer failed', 'an exception in a callback is reported');
			performance.mark('five');
			new PerformanceObserver(function(list) {
				checkEq(calls.length, 2, 'a second callback');
				checkEq(calls[1].names + ':' + calls[1].dropped, 'five:undefined', 'later callbacks get no dropped count');
				checkEq(list.getEntries().map(function(e) { return e.name; }).join(), 'one,two,three,four,five',
					'a buffered observer gets the earlier entries');
				checkEq(unexpected.join(), '', 'observers without entries are not called');
				__errors.splice(__errors.indexOf('the observers did not finish'), 1);
			}).observe({ type: 'mark', buffered: true });
		}
	`)
}

// perf_hooks exports the web platform's performance.
func TestPerfHooksIsTheWebPerformance(t *testing.T) {
	r := newWebEventsRuntime(t)
	defer r.Close()
	runWebEventsScript(t, r, `
		var perfHooks = require('perf_hooks');
		check(perfHooks.performance === performance, 'perf_hooks.performance');
		check(perfHooks.PerformanceObserver === PerformanceObserver, 'perf_hooks.PerformanceObserver');
		check(perfHooks.PerformanceMark === PerformanceMark, 'perf_hooks.PerformanceMark');
		check(performance.mark('node') instanceof PerformanceMark, 'mark() under NodeCompat');
	`)
}
