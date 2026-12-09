package ramune

// installWebPerformance installs the Performance interface and the
// performance attribute of High Resolution Time, with the performance
// timeline (getEntries, PerformanceEntry, PerformanceObserver) and user
// timing (mark, measure, PerformanceMark, PerformanceMeasure). It runs on the
// web events layer, whose clock it reads.
//
// https://w3c.github.io/hr-time/
// https://w3c.github.io/performance-timeline/
// https://w3c.github.io/user-timing/
func (r *Runtime) installWebPerformance() error {
	return r.execLocked(webPerformanceJSSource())
}

func webPerformanceJSSource() string {
	return `
(function() {
'use strict';

var web = globalThis.__webEvents;
var defineGlobal = web.defineGlobal;
var defineAccessor = web.defineAccessor;
var defineMethod = web.defineMethod;
var defineToStringTag = web.defineToStringTag;
var setLength = web.setLength;
var webIDLString = web.webIDLString;
var dictionaryObject = web.dictionaryObject;
var reportException = web.reportException;
// The current high resolution time, in milliseconds from the time origin.
var currentTime = web.now;
var timeOrigin = web.timeOrigin;
var structuredClone = globalThis.structuredClone;
var EventTarget = globalThis.EventTarget;
var DOMException = globalThis.DOMException;
var eventLoop = globalThis.__eventLoop;
var internal = globalThis.__ramuneWebInternal;
var setTimeoutFunction = globalThis.setTimeout;
var construct = Reflect.construct;
var iteratorSymbol = Symbol.iterator;

function illegalConstructor() {
	return new TypeError('Illegal constructor');
}

function illegalInvocation() {
	return new TypeError('Illegal invocation');
}

function requireArguments(count, required, operation) {
	if (count < required) {
		throw new TypeError(operation + ': ' + required + ' argument' + (required === 1 ? '' : 's') +
			' required, but only ' + count + ' present.');
	}
}

// DOMHighResTimeStamp is a double: a finite number.
function timeStamp(value, member) {
	var x = +value;
	if (x !== x || x === Infinity || x === -Infinity) throw new TypeError(member + ' is not a finite number');
	return x;
}

// (DOMString or DOMHighResTimeStamp): a number is a time stamp, and anything
// else converts to the name of a mark.
function markOrTimeStamp(value, member) {
	return typeof value === 'number' ? timeStamp(value, member) : webIDLString(value);
}

// https://webidl.spec.whatwg.org/#js-sequence: sequence<DOMString>.
function sequenceOfStrings(value, member) {
	if (value === null || (typeof value !== 'object' && typeof value !== 'function')) {
		throw new TypeError(member + ' is not a sequence');
	}
	var method = value[iteratorSymbol];
	if (typeof method !== 'function') throw new TypeError(member + ' is not iterable');
	var iterator = method.call(value);
	var next = iterator.next;
	var result = [];
	for (;;) {
		var step = next.call(iterator);
		if (step === null || (typeof step !== 'object' && typeof step !== 'function')) {
			throw new TypeError('The iterator result is not an object');
		}
		if (step.done) return result;
		result.push(webIDLString(step.value));
	}
}

// Observers are notified in a task, after the script that queued the entry.
function queueTask(task) {
	if (eventLoop && typeof eventLoop.queueTask === 'function') eventLoop.queueTask(task);
	else setTimeoutFunction(task, 0);
}

// --- PerformanceEntry ---
// https://w3c.github.io/performance-timeline/#the-performanceentry-interface

var entryToken = {};
// Node's util.inspect, which the classes' inspect.custom methods call as
// Node's do (lib/internal/perf); the inspect module loads on first use.
var ramuneUtil = globalThis.__ramuneUtil;
var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');
// Node's: the name, then the data one level deeper.
function inspectAs(name, data, options) {
	const opts = {
		...options,
		depth: options.depth == null ? null : options.depth - 1,
	};

	return name + ' ' + ramuneUtil.load().inspect(data, opts);
}

var entryStates = new WeakMap();

function entryStateOf(value) {
	var state = entryStates.get(value);
	if (!state) throw illegalInvocation();
	return state;
}

class PerformanceEntry {
	constructor(token, state) {
		if (token !== entryToken) throw illegalConstructor();
		entryStates.set(this, state);
	}
	get name() { return entryStateOf(this).name; }
	get entryType() { return entryStateOf(this).entryType; }
	get startTime() { return entryStateOf(this).startTime; }
	get duration() { return entryStateOf(this).duration; }
	// Only the entries of a Window have a navigation; 0 is the absence of one.
	get navigationId() {
		entryStateOf(this);
		return 0;
	}
	// The default toJSON: the attributes of PerformanceEntry.
	toJSON() {
		var state = entryStateOf(this);
		return {
			name: state.name, entryType: state.entryType, startTime: state.startTime,
			duration: state.duration, navigationId: 0
		};
	}
	// Node's: the entry's JSON.
	[customInspectSymbol](depth, options) {
		if (depth < 0) return this;
		return inspectAs(this.constructor.name, this.toJSON(), options);
	}
}

// An entry of the interface Interface, a subclass of PerformanceEntry,
// without running the constructor of Interface.
function createEntry(Interface, state) {
	return construct(PerformanceEntry, [entryToken, state], Interface);
}

function detailOf(value, interfaceName) {
	var state = entryStateOf(value);
	if (state.interfaceName !== interfaceName) throw illegalInvocation();
	return state.detail;
}

// --- PerformanceMark ---
// https://w3c.github.io/user-timing/#performancemark

// The PerformanceMarkOptions dictionary: detail and startTime.
function markOptions(value) {
	var dictionary = dictionaryObject(value);
	var options = { detail: undefined, startTime: undefined };
	if (dictionary === null) return options;
	options.detail = dictionary.detail;
	var startTime = dictionary.startTime;
	if (startTime !== undefined) options.startTime = timeStamp(startTime, 'startTime');
	return options;
}

// The steps of the PerformanceMark constructor, which this global (not a
// Window) runs without the check of PerformanceTiming's attribute names.
function markState(markName, options) {
	var startTime;
	if (options.startTime !== undefined) {
		if (options.startTime < 0) throw new TypeError("'" + markName + "' cannot have a negative start time.");
		startTime = options.startTime;
	} else {
		startTime = currentTime();
	}
	var detail = options.detail === undefined || options.detail === null ? null : structuredClone(options.detail);
	return {
		interfaceName: 'PerformanceMark', name: markName, entryType: 'mark',
		startTime: startTime, duration: 0, detail: detail
	};
}

class PerformanceMark extends PerformanceEntry {
	constructor(markName, markOptions_) {
		requireArguments(arguments.length, 1, "Failed to construct 'PerformanceMark'");
		markName = webIDLString(markName);
		var state = markState(markName, markOptions(markOptions_));
		super(entryToken, state);
	}
	get detail() { return detailOf(this, 'PerformanceMark'); }
}

// --- PerformanceMeasure ---
// https://w3c.github.io/user-timing/#performancemeasure

class PerformanceMeasure extends PerformanceEntry {
	constructor() {
		throw illegalConstructor();
	}
	get detail() { return detailOf(this, 'PerformanceMeasure'); }
}

// The PerformanceMeasureOptions dictionary: detail, duration, end and start.
function measureOptions(value) {
	var options = { detail: undefined, duration: undefined, end: undefined, start: undefined };
	if (value === undefined || value === null) return options;
	options.detail = value.detail;
	var duration = value.duration;
	if (duration !== undefined) options.duration = timeStamp(duration, 'duration');
	var end = value.end;
	if (end !== undefined) options.end = markOrTimeStamp(end, 'end');
	var start = value.start;
	if (start !== undefined) options.start = markOrTimeStamp(start, 'start');
	return options;
}

// The read-only attributes of PerformanceTiming, whose names a measure takes
// for navigation timing in a Window.
var performanceTimingAttributes = [
	'navigationStart', 'unloadEventStart', 'unloadEventEnd', 'redirectStart', 'redirectEnd',
	'fetchStart', 'domainLookupStart', 'domainLookupEnd', 'connectStart', 'connectEnd',
	'secureConnectionStart', 'requestStart', 'responseStart', 'responseEnd', 'domLoading',
	'domInteractive', 'domContentLoadedEventStart', 'domContentLoadedEventEnd', 'domComplete',
	'loadEventStart', 'loadEventEnd'
];

// https://w3c.github.io/user-timing/#dfn-convert-a-mark-to-a-timestamp
function markToTimestamp(mark) {
	if (typeof mark === 'string') {
		// Converting such a name to a timestamp fails in a global that is
		// not a Window.
		if (performanceTimingAttributes.indexOf(mark) !== -1) {
			throw new TypeError("'" + mark + "' is an attribute of PerformanceTiming, which only a Window has.");
		}
		var buffer = entryTuples.mark.buffer;
		for (var i = buffer.length - 1; i >= 0; i--) {
			var state = entryStates.get(buffer[i]);
			if (state.name === mark) return state.startTime;
		}
		throw new DOMException("The mark '" + mark + "' does not exist.", 'SyntaxError');
	}
	if (mark < 0) throw new TypeError("'" + mark + "' is a negative time stamp.");
	return mark;
}

// The steps of measure() from its converted arguments: options is the
// PerformanceMeasureOptions dictionary, or null when startOrMeasureOptions
// is the name of a start mark, startMark.
function measureState(measureName, options, startMark, endMark) {
	if (options !== null && (options.start !== undefined || options.end !== undefined ||
		options.duration !== undefined || options.detail !== undefined)) {
		if (endMark !== null) {
			throw new TypeError('A PerformanceMeasureOptions object cannot be given with an end mark.');
		}
		if (options.start === undefined && options.end === undefined) {
			throw new TypeError('A PerformanceMeasureOptions object needs a start or an end.');
		}
		if (options.start !== undefined && options.duration !== undefined && options.end !== undefined) {
			throw new TypeError('A PerformanceMeasureOptions object cannot have a start, a duration and an end.');
		}
	}
	var endTime;
	if (endMark !== null) {
		endTime = markToTimestamp(endMark);
	} else if (options !== null && options.end !== undefined) {
		endTime = markToTimestamp(options.end);
	} else if (options !== null && options.start !== undefined && options.duration !== undefined) {
		endTime = markToTimestamp(options.start) + markToTimestamp(options.duration);
	} else {
		endTime = currentTime();
	}
	var startTime;
	if (options !== null && options.start !== undefined) {
		startTime = markToTimestamp(options.start);
	} else if (options !== null && options.duration !== undefined && options.end !== undefined) {
		startTime = markToTimestamp(options.end) - markToTimestamp(options.duration);
	} else if (startMark !== null) {
		startTime = markToTimestamp(startMark);
	} else {
		startTime = 0;
	}
	var detail = options !== null && options.detail !== undefined ? structuredClone(options.detail) : null;
	return {
		interfaceName: 'PerformanceMeasure', name: measureName, entryType: 'measure',
		startTime: startTime, duration: endTime - startTime, detail: detail
	};
}

// --- PerformanceServerTiming ---
// https://w3c.github.io/server-timing/#the-performanceservertiming-interface

var serverTimingToken = {};
var serverTimingStates = new WeakMap();

function serverTimingStateOf(value) {
	var state = serverTimingStates.get(value);
	if (!state) throw illegalInvocation();
	return state;
}

class PerformanceServerTiming {
	constructor(token, name, params) {
		if (token !== serverTimingToken) throw illegalConstructor();
		serverTimingStates.set(this, { name: name, params: params });
	}
	get name() { return serverTimingStateOf(this).name; }
	get duration() {
		var params = serverTimingStateOf(this).params;
		if (!Object.prototype.hasOwnProperty.call(params, 'dur')) return 0;
		// HTML's rules for parsing floating-point number values; a value
		// that does not start with a finite number is an error, exposed as 0.
		// https://html.spec.whatwg.org/multipage/common-microsyntaxes.html#rules-for-parsing-floating-point-number-values
		var match = /^[\t\n\f\r ]*([+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?)/.exec(params.dur);
		return match === null ? 0 : +match[1];
	}
	get description() {
		var params = serverTimingStateOf(this).params;
		return Object.prototype.hasOwnProperty.call(params, 'desc') ? params.desc : '';
	}
	toJSON() {
		var state = serverTimingStateOf(this);
		return { name: state.name, duration: this.duration, description: this.description };
	}
}

function trimHTTPWhitespace(s) {
	return s.replace(/^[\t ]+|[\t ]+$/g, '');
}

// Fetch's get, decode, and split for a header value: commas split the list,
// except inside a quoted string.
// https://fetch.spec.whatwg.org/#concept-header-list-get-decode-split
function splitHeaderValue(value) {
	var values = [], current = '', quoted = false;
	for (var i = 0; i < value.length; i++) {
		var c = value.charAt(i);
		if (c === '\\' && quoted && i + 1 < value.length) {
			current += c + value.charAt(i + 1);
			i++;
			continue;
		}
		if (c === '"') quoted = !quoted;
		if (c === ',' && !quoted) {
			values.push(trimHTTPWhitespace(current));
			current = '';
		} else {
			current += c;
		}
	}
	values.push(trimHTTPWhitespace(current));
	return values;
}

function splitServerTimingSegments(field) {
	var segments = [], current = '', quoted = false;
	for (var i = 0; i < field.length; i++) {
		var c = field.charAt(i);
		if (c === '\\' && quoted && i + 1 < field.length) {
			current += c + field.charAt(i + 1);
			i++;
			continue;
		}
		if (c === '"') quoted = !quoted;
		if (c === ';' && !quoted) {
			segments.push(current);
			current = '';
		} else {
			current += c;
		}
	}
	segments.push(current);
	return segments;
}

function parseHTTPQuotedString(value) {
	if (value.charAt(0) !== '"') return value.replace(/^[\t ]+|[\t ]+$/g, '');
	var out = '';
	for (var i = 1; i < value.length; i++) {
		var c = value.charAt(i);
		if (c === '\\' && i + 1 < value.length) {
			out += value.charAt(i + 1);
			i++;
		} else if (c === '"') {
			break;
		} else {
			out += c;
		}
	}
	return out;
}

// Parse one server-timing metric after get, decode, and split has separated
// it from the other metrics of the header field list.
// https://w3c.github.io/server-timing/#parse-a-server-timing-header-field
function parseServerTimingMetric(field) {
	var segments = splitServerTimingSegments(field);
	var name = trimHTTPWhitespace(segments[0]);
	if (name === '') return null;
	var params = Object.create(null);
	for (var i = 1; i < segments.length; i++) {
		var segment = segments[i];
		var equals = segment.indexOf('=');
		var paramName = trimHTTPWhitespace(equals < 0 ? segment : segment.slice(0, equals));
		if (paramName === '' || Object.prototype.hasOwnProperty.call(params, paramName)) continue;
		var paramValue = equals < 0 ? '' : trimHTTPWhitespace(segment.slice(equals + 1));
		params[paramName] = parseHTTPQuotedString(paramValue);
	}
	return construct(PerformanceServerTiming, [serverTimingToken, name, params], PerformanceServerTiming);
}

// --- PerformanceResourceTiming ---
// https://w3c.github.io/resource-timing/#the-performanceresourcetiming-interface

function resourceEntryStateOf(value) {
	var state = entryStateOf(value);
	if (state.interfaceName !== 'PerformanceResourceTiming') throw illegalInvocation();
	return state;
}

function timestamp(value) {
	return value || 0;
}

class PerformanceResourceTiming extends PerformanceEntry {
	constructor() {
		throw illegalConstructor();
	}
	get initiatorType() { return resourceEntryStateOf(this).initiatorType; }
	get deliveryType() { return resourceEntryStateOf(this).deliveryType; }
	get nextHopProtocol() {
		var connection = resourceEntryStateOf(this).timing.connection;
		return connection === null ? '' : connection.alpn;
	}
	get workerStart() { resourceEntryStateOf(this); return 0; }
	get redirectStart() { return timestamp(resourceEntryStateOf(this).timing.redirectStartTime); }
	get redirectEnd() { return timestamp(resourceEntryStateOf(this).timing.redirectEndTime); }
	get fetchStart() { return timestamp(resourceEntryStateOf(this).timing.postRedirectStartTime); }
	get domainLookupStart() {
		var connection = resourceEntryStateOf(this).timing.connection;
		return connection === null ? 0 : timestamp(connection.domainLookupStart);
	}
	get domainLookupEnd() {
		var connection = resourceEntryStateOf(this).timing.connection;
		return connection === null ? 0 : timestamp(connection.domainLookupEnd);
	}
	get connectStart() {
		var connection = resourceEntryStateOf(this).timing.connection;
		return connection === null ? 0 : timestamp(connection.connectStart);
	}
	get connectEnd() {
		var connection = resourceEntryStateOf(this).timing.connection;
		return connection === null ? 0 : timestamp(connection.connectEnd);
	}
	get secureConnectionStart() {
		var connection = resourceEntryStateOf(this).timing.connection;
		return connection === null ? 0 : timestamp(connection.secureConnectionStart);
	}
	get requestStart() { return timestamp(resourceEntryStateOf(this).timing.finalNetworkRequestStartTime); }
	get finalResponseHeadersStart() { return timestamp(resourceEntryStateOf(this).timing.finalNetworkResponseStartTime); }
	get firstInterimResponseStart() { return timestamp(resourceEntryStateOf(this).timing.firstInterimResponseStartTime); }
	get responseStart() {
		resourceEntryStateOf(this);
		var first = this.firstInterimResponseStart;
		return first !== 0 ? first : this.finalResponseHeadersStart;
	}
	get responseEnd() { return timestamp(resourceEntryStateOf(this).timing.endTime); }
	get workerRouterEvaluationStart() { resourceEntryStateOf(this); return 0; }
	get workerCacheLookupStart() { resourceEntryStateOf(this); return 0; }
	get workerMatchedRouterSource() { resourceEntryStateOf(this); return ''; }
	get workerFinalRouterSource() { resourceEntryStateOf(this); return ''; }
	get transferSize() {
		var state = resourceEntryStateOf(this);
		if (state.cacheMode === 'local') return 0;
		if (state.cacheMode === 'validated') return 300;
		return state.resourceInfo.encodedSize + 300;
	}
	get encodedBodySize() { return resourceEntryStateOf(this).resourceInfo.encodedSize; }
	get decodedBodySize() { return resourceEntryStateOf(this).resourceInfo.decodedSize; }
	get responseStatus() { return resourceEntryStateOf(this).responseStatus; }
	get renderBlockingStatus() { resourceEntryStateOf(this); return 'non-blocking'; }
	get contentType() { return resourceEntryStateOf(this).resourceInfo.contentType; }
	get contentEncoding() { return resourceEntryStateOf(this).resourceInfo.contentEncoding; }
	get serverTiming() {
		// https://w3c.github.io/server-timing/#servertiming-attribute
		var headers = resourceEntryStateOf(this).timing.serverTimingHeaders;
		var entries = [];
		for (var i = 0; i < headers.length; i++) {
			var fields = splitHeaderValue(headers[i]);
			for (var j = 0; j < fields.length; j++) {
				var metric = parseServerTimingMetric(fields[j]);
				if (metric !== null) entries.push(metric);
			}
		}
		return Object.freeze(entries);
	}
	toJSON() {
		resourceEntryStateOf(this);
		return {
			name: this.name, entryType: this.entryType, startTime: this.startTime, duration: this.duration,
			navigationId: this.navigationId, initiatorType: this.initiatorType, deliveryType: this.deliveryType,
			nextHopProtocol: this.nextHopProtocol, workerStart: this.workerStart,
			redirectStart: this.redirectStart, redirectEnd: this.redirectEnd, fetchStart: this.fetchStart,
			domainLookupStart: this.domainLookupStart, domainLookupEnd: this.domainLookupEnd,
			connectStart: this.connectStart, connectEnd: this.connectEnd,
			secureConnectionStart: this.secureConnectionStart, requestStart: this.requestStart,
			finalResponseHeadersStart: this.finalResponseHeadersStart,
			firstInterimResponseStart: this.firstInterimResponseStart,
			responseStart: this.responseStart, responseEnd: this.responseEnd,
			workerRouterEvaluationStart: this.workerRouterEvaluationStart,
			workerCacheLookupStart: this.workerCacheLookupStart,
			workerMatchedRouterSource: this.workerMatchedRouterSource,
			workerFinalRouterSource: this.workerFinalRouterSource,
			transferSize: this.transferSize, encodedBodySize: this.encodedBodySize,
			decodedBodySize: this.decodedBodySize, responseStatus: this.responseStatus,
			renderBlockingStatus: this.renderBlockingStatus, contentType: this.contentType,
			contentEncoding: this.contentEncoding, serverTiming: this.serverTiming
		};
	}
}

// --- The performance entry buffer map ---
// https://w3c.github.io/performance-timeline/#performance-timeline
// Marks and measures are the entry types of this global. Their buffers keep
// every entry: their registry entries set no buffer size.

function entryTuple() {
	return { buffer: [], maxBufferSize: Infinity, availableFromTimeline: true, droppedEntriesCount: 0 };
}

var supportedEntryTypes = Object.freeze(['mark', 'measure', 'resource']);
var entryTuples = Object.create(null);
entryTuples.mark = entryTuple();
entryTuples.measure = entryTuple();
entryTuples.resource = entryTuple();
entryTuples.resource.maxBufferSize = 250;
// Resource Timing's secondary buffer and full-event state. The primary
// buffer is entryTuples.resource.buffer, whose length is the current size.
// https://w3c.github.io/resource-timing/#extensions-to-the-performance-interface
var resourceTimingState = { fullEventPending: false, secondaryBuffer: [] };

function tupleOf(entryType) {
	return supportedEntryTypes.indexOf(entryType) === -1 ? null : entryTuples[entryType];
}

// https://w3c.github.io/performance-timeline/#dfn-determine-if-a-performance-entry-buffer-is-full
function isBufferFull(tuple) {
	if (tuple.buffer.length < tuple.maxBufferSize) return false;
	tuple.droppedEntriesCount++;
	return true;
}

// Chronological order with respect to startTime; the sort is stable.
function byStartTime(a, b) {
	return entryStates.get(a).startTime - entryStates.get(b).startTime;
}

// https://w3c.github.io/performance-timeline/#dfn-filter-buffer-by-name-and-type
function filterBuffer(buffer, name, type) {
	var result = [];
	for (var i = 0; i < buffer.length; i++) {
		var state = entryStates.get(buffer[i]);
		if (type !== null && type !== state.entryType) continue;
		if (name !== null && name !== state.name) continue;
		result.push(buffer[i]);
	}
	return result.sort(byStartTime);
}

// https://w3c.github.io/performance-timeline/#dfn-filter-buffer-map-by-name-and-type
function filterBufferMap(name, type) {
	var tuples = [];
	if (type !== null) {
		var tuple = tupleOf(type);
		if (tuple !== null) tuples.push(tuple);
	} else {
		for (var i = 0; i < supportedEntryTypes.length; i++) tuples.push(entryTuples[supportedEntryTypes[i]]);
	}
	var result = [];
	for (var j = 0; j < tuples.length; j++) {
		if (!tuples[j].availableFromTimeline) continue;
		var entries = filterBuffer(tuples[j].buffer, name, type);
		for (var k = 0; k < entries.length; k++) result.push(entries[k]);
	}
	return result.sort(byStartTime);
}

function clearEntries(entryType, name) {
	var tuple = entryTuples[entryType];
	if (name === null) {
		tuple.buffer = [];
		return;
	}
	tuple.buffer = tuple.buffer.filter(function(entry) {
		return entryStates.get(entry).name !== name;
	});
}

// --- The resource timing buffer ---
// https://w3c.github.io/resource-timing/#add-a-performanceresourcetiming-entry

function canAddResourceTimingEntry() {
	var tuple = entryTuples.resource;
	return tuple.buffer.length < tuple.maxBufferSize;
}

function copySecondaryResourceBuffer() {
	var tuple = entryTuples.resource;
	var secondary = resourceTimingState.secondaryBuffer;
	while (secondary.length !== 0 && canAddResourceTimingEntry()) {
		tuple.buffer.push(secondary.shift());
	}
}

function fireResourceTimingBufferFullEvent() {
	for (;;) {
		if (resourceTimingState.secondaryBuffer.length === 0) break;
		var before = resourceTimingState.secondaryBuffer.length;
		if (!canAddResourceTimingEntry()) {
			web.dispatchEvent(performance, new Event('resourcetimingbufferfull'), true);
		}
		copySecondaryResourceBuffer();
		var after = resourceTimingState.secondaryBuffer.length;
		if (before <= after) {
			resourceTimingState.secondaryBuffer = [];
			break;
		}
	}
	resourceTimingState.fullEventPending = false;
}

// Resource Timing replaces the generic timeline buffer insertion with this
// algorithm, whose secondary buffer gives the buffer-full event handler a
// chance to make room. queueEntry still notifies current observers first.
function addResourceTimingEntry(entry) {
	var tuple = entryTuples.resource;
	if (canAddResourceTimingEntry() && !resourceTimingState.fullEventPending) {
		tuple.buffer.push(entry);
		return;
	}
	if (!resourceTimingState.fullEventPending) {
		resourceTimingState.fullEventPending = true;
		queueTask(fireResourceTimingBufferFullEvent);
	}
	resourceTimingState.secondaryBuffer.push(entry);
	// An entry that cannot enter the primary buffer when it arrives is a
	// dropped timeline entry, even when a later buffer-full copy keeps it in
	// the secondary buffer.
	tuple.droppedEntriesCount++;
}

// Mark resource timing for one fetch() response. report is Ramune's
// serialized fetch timing info, response body info, and response metadata;
// its times are already on this global's High Resolution Time clock.
// https://w3c.github.io/resource-timing/#mark-resource-timing
function markResourceTiming(report) {
	if (!report) return null;
	var contentType = '';
	if (report.contentTypeHeader && internal && typeof internal.mimeTypeEssence === 'function') {
		contentType = internal.mimeTypeEssence(report.contentTypeHeader);
	}
	var timing = {
		redirectStartTime: report.redirectStartTime || 0,
		redirectEndTime: report.redirectEndTime || 0,
		postRedirectStartTime: report.postRedirectStartTime || 0,
		finalNetworkRequestStartTime: report.finalNetworkRequestStartTime || 0,
		firstInterimResponseStartTime: report.firstInterimResponseStartTime || 0,
		finalNetworkResponseStartTime: report.finalNetworkResponseStartTime || 0,
		endTime: report.endTime || 0,
		connection: report.connection || null,
		serverTimingHeaders: report.serverTiming || []
	};
	var state = {
		interfaceName: 'PerformanceResourceTiming', name: report.name, entryType: 'resource',
		startTime: report.startTime || 0,
		duration: timing.endTime === 0 ? 0 : timing.endTime - (report.startTime || 0),
		initiatorType: 'fetch', deliveryType: '', cacheMode: '', timing: timing,
		resourceInfo: {
			encodedSize: report.encodedBodySize || 0,
			decodedSize: report.decodedBodySize || 0,
			contentType: contentType,
			contentEncoding: report.contentEncoding || ''
		},
		responseStatus: report.responseStatus || 0
	};
	var entry = createEntry(PerformanceResourceTiming, state);
	queueEntry(entry, true);
	addResourceTimingEntry(entry);
	return entry;
}
if (internal) internal.markResourceTiming = markResourceTiming;

// --- PerformanceObserver ---
// https://w3c.github.io/performance-timeline/#the-performanceobserver-interface

var observerStates = new WeakMap();
// The registered performance observers: an observer with its options list.
var registeredObservers = [];
var observerTaskQueued = false;

function observerStateOf(value) {
	var state = observerStates.get(value);
	if (!state) throw illegalInvocation();
	return state;
}

function registrationOf(observer) {
	for (var i = 0; i < registeredObservers.length; i++) {
		if (registeredObservers[i].observer === observer) return registeredObservers[i];
	}
	return null;
}

// The PerformanceObserverInit dictionary: buffered, entryTypes and type.
function observerInit(value) {
	var dictionary = dictionaryObject(value);
	var options = { buffered: undefined, entryTypes: undefined, type: undefined };
	if (dictionary === null) return options;
	var buffered = dictionary.buffered;
	if (buffered !== undefined) options.buffered = !!buffered;
	var entryTypes = dictionary.entryTypes;
	if (entryTypes !== undefined) options.entryTypes = sequenceOfStrings(entryTypes, 'entryTypes');
	var type = dictionary.type;
	if (type !== undefined) options.type = webIDLString(type);
	return options;
}

function observes(options, entryType) {
	if (options.type !== undefined) return options.type === entryType;
	return options.entryTypes.indexOf(entryType) !== -1;
}

// https://w3c.github.io/performance-timeline/#dfn-queue-a-performanceentry
// Every mark and measure is to be added: their registry entries do not
// filter entries.
function queueEntry(entry, skipPerformanceBuffer) {
	var entryType = entryStates.get(entry).entryType;
	var interested = [];
	for (var i = 0; i < registeredObservers.length; i++) {
		var registered = registeredObservers[i];
		for (var j = 0; j < registered.options.length; j++) {
			if (observes(registered.options[j], entryType)) {
				interested.push(registered.observer);
				break;
			}
		}
	}
	for (var k = 0; k < interested.length; k++) observerStates.get(interested[k]).buffer.push(entry);
	var tuple = entryTuples[entryType];
	if (!skipPerformanceBuffer && !isBufferFull(tuple)) tuple.buffer.push(entry);
	queuePerformanceObserverTask();
}

// https://w3c.github.io/performance-timeline/#dfn-queue-the-performanceobserver-task
function queuePerformanceObserverTask() {
	if (observerTaskQueued) return;
	observerTaskQueued = true;
	queueTask(notifyObservers);
}

function notifyObservers() {
	observerTaskQueued = false;
	var notifyList = registeredObservers.slice();
	for (var i = 0; i < notifyList.length; i++) {
		var registered = notifyList[i];
		var observer = registered.observer;
		var state = observerStates.get(observer);
		var entries = state.buffer;
		if (entries.length === 0) continue;
		state.buffer = [];
		var entryList = new PerformanceObserverEntryList(entryListToken, entries);
		var droppedEntriesCount = null;
		if (state.requiresDroppedEntries) {
			droppedEntriesCount = 0;
			for (var j = 0; j < registered.options.length; j++) {
				var options = registered.options[j];
				var types = options.type !== undefined ? [options.type] : options.entryTypes;
				for (var k = 0; k < types.length; k++) {
					var tuple = tupleOf(types[k]);
					if (tuple !== null) droppedEntriesCount += tuple.droppedEntriesCount;
				}
			}
			state.requiresDroppedEntries = false;
		}
		var callbackOptions = {};
		if (droppedEntriesCount !== null) callbackOptions.droppedEntriesCount = droppedEntriesCount;
		try {
			state.callback.call(observer, entryList, observer, callbackOptions);
		} catch (e) {
			reportException(e);
		}
	}
}

class PerformanceObserver {
	constructor(callback) {
		requireArguments(arguments.length, 1, "Failed to construct 'PerformanceObserver'");
		if (typeof callback !== 'function') {
			throw new TypeError("Failed to construct 'PerformanceObserver': the callback is not a function.");
		}
		// The observer type is 'undefined', 'single' (observing by type)
		// or 'multiple' (by entryTypes).
		observerStates.set(this, { callback: callback, buffer: [], type: 'undefined', requiresDroppedEntries: true });
	}
	observe(options) {
		var state = observerStateOf(this);
		options = observerInit(options);
		if (options.entryTypes === undefined && options.type === undefined) {
			throw new TypeError("Failed to execute 'observe' on 'PerformanceObserver': entryTypes or type is required.");
		}
		if (options.entryTypes !== undefined && (options.type !== undefined || options.buffered !== undefined)) {
			throw new TypeError("Failed to execute 'observe' on 'PerformanceObserver': " +
				'entryTypes cannot be given with type or buffered.');
		}
		if (state.type === 'undefined') state.type = options.entryTypes !== undefined ? 'multiple' : 'single';
		if (state.type === 'single' && options.entryTypes !== undefined) {
			throw new DOMException('This observer observes by type, not by entryTypes.', 'InvalidModificationError');
		}
		if (state.type === 'multiple' && options.type !== undefined) {
			throw new DOMException('This observer observes by entryTypes, not by type.', 'InvalidModificationError');
		}
		state.requiresDroppedEntries = true;
		var registered = registrationOf(this);
		if (state.type === 'multiple') {
			var entryTypes = options.entryTypes.filter(function(type) { return tupleOf(type) !== null; });
			if (entryTypes.length === 0) return;
			if (registered !== null) registered.options = [options];
			else registeredObservers.push({ observer: this, options: [options] });
			return;
		}
		var tuple = tupleOf(options.type);
		if (tuple === null) return;
		if (registered !== null) {
			var replaced = false;
			for (var i = 0; i < registered.options.length; i++) {
				if (registered.options[i].type === options.type) {
					registered.options[i] = options;
					replaced = true;
					break;
				}
			}
			if (!replaced) registered.options.push(options);
		} else {
			registeredObservers.push({ observer: this, options: [options] });
		}
		if (options.buffered) {
			for (var j = 0; j < tuple.buffer.length; j++) state.buffer.push(tuple.buffer[j]);
			queuePerformanceObserverTask();
		}
	}
	disconnect() {
		var state = observerStateOf(this);
		for (var i = 0; i < registeredObservers.length; i++) {
			if (registeredObservers[i].observer === this) {
				registeredObservers.splice(i, 1);
				break;
			}
		}
		state.buffer = [];
	}
	takeRecords() {
		var state = observerStateOf(this);
		var records = state.buffer;
		state.buffer = [];
		return records;
	}
	// Node's: connected while it is registered, pending while its callback
	// is due (it has entries), and the supported types it observes.
	[customInspectSymbol](depth, options) {
		if (depth < 0) return this;
		var state = observerStateOf(this);
		var registered = registrationOf(this);
		var entryTypes = [];
		if (registered !== null) {
			for (var i = 0; i < registered.options.length; i++) {
				var types = registered.options[i].type !== undefined ? [registered.options[i].type] : registered.options[i].entryTypes;
				for (var j = 0; j < types.length; j++) {
					if (tupleOf(types[j]) !== null && entryTypes.indexOf(types[j]) === -1) entryTypes.push(types[j]);
				}
			}
		}
		return inspectAs('PerformanceObserver', {
			connected: registered !== null,
			pending: state.buffer.length > 0,
			entryTypes: entryTypes,
			buffer: state.buffer,
		}, options);
	}
	static get supportedEntryTypes() {
		return supportedEntryTypes;
	}
}

// --- PerformanceObserverEntryList ---

var entryListToken = {};
var entryLists = new WeakMap();

function entriesOf(value) {
	var entries = entryLists.get(value);
	if (!entries) throw illegalInvocation();
	return entries;
}

class PerformanceObserverEntryList {
	constructor(token, entries) {
		if (token !== entryListToken) throw illegalConstructor();
		entryLists.set(this, entries);
	}
	getEntries() {
		return filterBuffer(entriesOf(this), null, null);
	}
	getEntriesByType(type) {
		var entries = entriesOf(this);
		requireArguments(arguments.length, 1, "Failed to execute 'getEntriesByType' on 'PerformanceObserverEntryList'");
		return filterBuffer(entries, null, webIDLString(type));
	}
	getEntriesByName(name, type) {
		var entries = entriesOf(this);
		requireArguments(arguments.length, 1, "Failed to execute 'getEntriesByName' on 'PerformanceObserverEntryList'");
		name = webIDLString(name);
		return filterBuffer(entries, name, type === undefined ? null : webIDLString(type));
	}
	// Node's: the entries, in the order of their start times.
	[customInspectSymbol](depth, options) {
		if (depth < 0) return this;
		return inspectAs('PerformanceObserverEntryList', filterBuffer(entriesOf(this), null, null), options);
	}
}

// --- Performance ---
// https://w3c.github.io/hr-time/#sec-performance

var performanceToken = {};
var performanceObjects = new WeakSet();

function checkPerformance(value) {
	if (!performanceObjects.has(value)) throw illegalInvocation();
}

class Performance extends EventTarget {
	constructor(token) {
		if (token !== performanceToken) throw illegalConstructor();
		super();
		performanceObjects.add(this);
	}
	now() {
		checkPerformance(this);
		return currentTime();
	}
	get timeOrigin() {
		checkPerformance(this);
		return timeOrigin;
	}
	// The default toJSON: timeOrigin is the attribute of Performance.
	toJSON() {
		checkPerformance(this);
		return { timeOrigin: timeOrigin };
	}
	getEntries() {
		checkPerformance(this);
		return filterBufferMap(null, null);
	}
	getEntriesByType(type) {
		checkPerformance(this);
		requireArguments(arguments.length, 1, "Failed to execute 'getEntriesByType' on 'Performance'");
		return filterBufferMap(null, webIDLString(type));
	}
	getEntriesByName(name, type) {
		checkPerformance(this);
		requireArguments(arguments.length, 1, "Failed to execute 'getEntriesByName' on 'Performance'");
		name = webIDLString(name);
		return filterBufferMap(name, type === undefined ? null : webIDLString(type));
	}
	mark(markName, markOptions_) {
		checkPerformance(this);
		requireArguments(arguments.length, 1, "Failed to execute 'mark' on 'Performance'");
		markName = webIDLString(markName);
		var entry = createEntry(PerformanceMark, markState(markName, markOptions(markOptions_)));
		queueEntry(entry);
		return entry;
	}
	clearMarks(markName) {
		checkPerformance(this);
		clearEntries('mark', markName === undefined ? null : webIDLString(markName));
	}
	measure(measureName, startOrMeasureOptions, endMark) {
		checkPerformance(this);
		requireArguments(arguments.length, 1, "Failed to execute 'measure' on 'Performance'");
		measureName = webIDLString(measureName);
		// (DOMString or PerformanceMeasureOptions), {} when omitted:
		// undefined, null and objects convert to the dictionary.
		var options = null, startMark = null;
		var start = startOrMeasureOptions;
		if (start === undefined || start === null || typeof start === 'object' || typeof start === 'function') {
			options = measureOptions(start);
		} else {
			startMark = webIDLString(start);
		}
		endMark = endMark === undefined ? null : webIDLString(endMark);
		var entry = createEntry(PerformanceMeasure, measureState(measureName, options, startMark, endMark));
		queueEntry(entry);
		return entry;
	}
	clearMeasures(measureName) {
		checkPerformance(this);
		clearEntries('measure', measureName === undefined ? null : webIDLString(measureName));
	}
	// https://w3c.github.io/resource-timing/#dom-performance-clearresourcetimings
	clearResourceTimings() {
		checkPerformance(this);
		entryTuples.resource.buffer = [];
	}
	// https://w3c.github.io/resource-timing/#dom-performance-setresourcetimingbuffersize
	setResourceTimingBufferSize(maxSize) {
		checkPerformance(this);
		requireArguments(arguments.length, 1, "Failed to execute 'setResourceTimingBufferSize' on 'Performance'");
		var number = +maxSize;
		if (number !== number || number === Infinity || number === -Infinity) throw new TypeError('maxSize is not a finite number');
		entryTuples.resource.maxBufferSize = number >>> 0;
	}
}

// --- WebIDL shapes ---

function finishInterface(C, name, length, methods, attributes) {
	setLength(C, length);
	defineToStringTag(C.prototype, name);
	methods.forEach(function(method) {
		var fn = C.prototype[method[0]];
		setLength(fn, method[1]);
		defineMethod(C.prototype, method[0], fn);
	});
	attributes.forEach(function(attribute) {
		defineAccessor(C.prototype, attribute, Object.getOwnPropertyDescriptor(C.prototype, attribute).get);
	});
	defineGlobal(name, C);
}

finishInterface(PerformanceEntry, 'PerformanceEntry', 0, [['toJSON', 0]],
	['name', 'entryType', 'startTime', 'duration', 'navigationId']);
finishInterface(PerformanceMark, 'PerformanceMark', 1, [], ['detail']);
finishInterface(PerformanceMeasure, 'PerformanceMeasure', 0, [], ['detail']);
finishInterface(PerformanceServerTiming, 'PerformanceServerTiming', 0, [['toJSON', 0]],
	['name', 'duration', 'description']);
finishInterface(PerformanceResourceTiming, 'PerformanceResourceTiming', 0, [['toJSON', 0]], [
	'initiatorType', 'deliveryType', 'nextHopProtocol', 'workerStart', 'redirectStart', 'redirectEnd',
	'fetchStart', 'domainLookupStart', 'domainLookupEnd', 'connectStart', 'connectEnd',
	'secureConnectionStart', 'requestStart', 'finalResponseHeadersStart', 'firstInterimResponseStart',
	'responseStart', 'responseEnd', 'workerRouterEvaluationStart', 'workerCacheLookupStart',
	'workerMatchedRouterSource', 'workerFinalRouterSource', 'transferSize', 'encodedBodySize',
	'decodedBodySize', 'responseStatus', 'renderBlockingStatus', 'contentType', 'contentEncoding',
	'serverTiming'
]);
finishInterface(PerformanceObserver, 'PerformanceObserver', 1,
	[['observe', 0], ['disconnect', 0], ['takeRecords', 0]], []);
defineAccessor(PerformanceObserver, 'supportedEntryTypes',
	Object.getOwnPropertyDescriptor(PerformanceObserver, 'supportedEntryTypes').get);
finishInterface(PerformanceObserverEntryList, 'PerformanceObserverEntryList', 0,
	[['getEntries', 0], ['getEntriesByType', 1], ['getEntriesByName', 1]], []);
finishInterface(Performance, 'Performance', 0, [
	['now', 0], ['toJSON', 0], ['getEntries', 0], ['getEntriesByType', 1], ['getEntriesByName', 1],
	['mark', 1], ['clearMarks', 0], ['measure', 1], ['clearMeasures', 0],
	['clearResourceTimings', 0], ['setResourceTimingBufferSize', 1]
], ['timeOrigin']);
web.defineEventHandlerAttribute(Performance.prototype, 'resourcetimingbufferfull', 'onresourcetimingbufferfull');

// The performance attribute of the global scope, [Replaceable]: assigning to
// it replaces it with a data property.
var performance = new Performance(performanceToken);
defineAccessor(globalThis, 'performance', function() {
	if (this !== undefined && this !== null && this !== globalThis) throw illegalInvocation();
	return performance;
}, function(value) {
	Object.defineProperty(globalThis, 'performance', { value: value, writable: true, enumerable: true, configurable: true });
});
})();
`
}
