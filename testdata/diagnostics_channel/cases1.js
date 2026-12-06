// Differential cases for Node.js's diagnostics_channel module, run by
// testdata/buffer/run.js. Channels are uniquely named per case so their
// process-wide registry does not couple one case to another.
'use strict';
const dc = require('diagnostics_channel');
const { AsyncLocalStorage } = require('async_hooks');

const cases = [];
function add(fn) { cases.push(fn); }

function show(value, depth = 0) {
  if (value instanceof Error) {
    return { error: value.name, code: value.code === undefined ? null : value.code, message: String(value.message) };
  }
  if (typeof value === 'symbol') return String(value);
  if (typeof value === 'function') return 'function:' + (value.name || '<anonymous>');
  if (value === null || typeof value !== 'object' || depth > 3) return value;
  if (Array.isArray(value)) return value.map((entry) => show(entry, depth + 1));
  const out = {};
  for (const key of Object.keys(value)) out[key] = show(value[key], depth + 1);
  return out;
}

function errorInfo(error) {
  return {
    name: error && error.name,
    code: error && error.code !== undefined ? error.code : null,
    message: String(error && error.message),
  };
}

function attempt(fn) {
  try {
    return { value: show(fn()) };
  } catch (error) {
    return { error: errorInfo(error) };
  }
}

function snapshot(context) {
  return show(context);
}

function eventRecorder(events) {
  return (message, name) => {
    events.push({
      message: snapshot(message),
      name: typeof name === 'symbol' ? String(name) : name,
      nameType: typeof name,
    });
  };
}

function tick() {
  return new Promise((resolve) => process.nextTick(resolve));
}

async function captureUncaught(fn) {
  const seen = [];
  const listener = (error, type) => {
    seen.push({ error: errorInfo(error), type });
  };
  process.on('uncaughtException', listener);
  try {
    let thrown;
    let result;
    try {
      result = fn();
    } catch (error) {
      thrown = errorInfo(error);
    }
    await tick();
    await tick();
    return { result: show(result), thrown, seen };
  } finally {
    process.removeListener('uncaughtException', listener);
  }
}

async function captureWarnings(fn) {
  const seen = [];
  const listener = (warning) => {
    seen.push({
      name: warning.name,
      code: warning.code === undefined ? null : warning.code,
      message: String(warning.message),
    });
  };
  process.on('warning', listener);
  try {
    const result = fn();
    await tick();
    await tick();
    return { result: show(result), seen };
  } finally {
    process.removeListener('warning', listener);
  }
}

function traceHandlers(events) {
  const handlers = {};
  for (const type of ['start', 'end', 'asyncStart', 'asyncEnd', 'error']) {
    handlers[type] = (message, name) => events.push([type, snapshot(message), String(name)]);
  }
  return handlers;
}

// The module object, require('node:'), and the public prototypes.
add(() => ({
  keys: Object.keys(dc),
  sameBare: require('diagnostics_channel') === dc,
  sameNodeScheme: require('node:diagnostics_channel') === dc,
  channelPrototype: Object.getOwnPropertyNames(dc.Channel.prototype),
  boundedPrototype: Object.getOwnPropertyNames(dc.BoundedChannel.prototype),
  classNames: [dc.Channel.name, dc.BoundedChannel.name],
}));

// import() namespaces of the bare and node: specifiers.
add(() => Promise.all([import('diagnostics_channel'), import('node:diagnostics_channel')]).then(([bare, nodeScheme]) => ({
  sameNamespace: bare === nodeScheme,
  keys: Reflect.ownKeys(bare).map(String),
  defaultIsModule: bare.default === dc,
  namedChannel: bare.channel === dc.channel,
  namedBoundedChannel: bare.boundedChannel === dc.boundedChannel,
  prototypeNull: Object.getPrototypeOf(bare) === null,
  tag: Object.prototype.toString.call(bare),
})));

// channel() identity and names, for strings and symbols.
add(() => {
  const sym = Symbol('channel-symbol');
  const stringA = dc.channel('basic');
  const stringB = dc.channel('basic');
  const symbolA = dc.channel(sym);
  const symbolB = dc.channel(sym);
  return {
    sameString: stringA === stringB,
    sameSymbol: symbolA === symbolB,
    different: stringA !== symbolA,
    stringName: stringA.name,
    emptyName: dc.channel('').name,
    symbolNameIsSymbol: symbolA.name === sym,
    symbolDescription: String(symbolA.name),
    hasString: dc.hasSubscribers('basic'),
    hasSymbol: dc.hasSubscribers(sym),
    hasMissing: dc.hasSubscribers('missing'),
  };
});

// publish passes the message and channel name to each subscriber in order.
add(() => {
  const events = [];
  const ch = dc.channel('publish-order');
  const sym = Symbol('publish-symbol');
  const symChannel = dc.channel(sym);
  const first = (message, name) => events.push(['first', show(message), name, ch.hasSubscribers]);
  const second = (message, name) => events.push(['second', show(message), name, ch.hasSubscribers]);
  ch.subscribe(first);
  ch.subscribe(second);
  const publishReturn = ch.publish({ value: 7 });
  const symbolEvents = [];
  const symSubscriber = (message, name) => symbolEvents.push([show(message), typeof name, name === sym]);
  symChannel.subscribe(symSubscriber);
  symChannel.publish('symbol-message');
  const cleanup = [ch.unsubscribe(first), ch.unsubscribe(second), symChannel.unsubscribe(symSubscriber)];
  return { events, symbolEvents, publishReturn, cleanup, hasAfter: ch.hasSubscribers };
});

// subscribe/unsubscribe as methods and as module functions, with their return values.
add(() => {
  const fn = () => {};
  const ch = dc.channel('subscribe-returns');
  const methodInactive = ch.unsubscribe(fn);
  const methodSubscribe = ch.subscribe(fn);
  const hasAfterMethodSubscribe = ch.hasSubscribers;
  const methodUnsubscribe = ch.unsubscribe(fn);
  const methodUnsubscribeAgain = ch.unsubscribe(fn);
  const moduleSubscribe = dc.subscribe('subscribe-returns', fn);
  const hasModule = dc.hasSubscribers('subscribe-returns');
  const moduleUnsubscribe = dc.unsubscribe('subscribe-returns', fn);
  const moduleUnsubscribeAgain = dc.unsubscribe('subscribe-returns', fn);
  return {
    methodInactive,
    methodSubscribe,
    hasAfterMethodSubscribe,
    methodUnsubscribe,
    methodUnsubscribeAgain,
    moduleSubscribe,
    hasModule,
    moduleUnsubscribe,
    moduleUnsubscribeAgain,
  };
});

// The same function is one subscription per subscribe() call, removed one at a time.
add(() => {
  const ch = dc.channel('same-function');
  const counts = [];
  const fn = () => counts.push('called');
  ch.subscribe(fn);
  ch.subscribe(fn);
  ch.publish();
  const first = ch.unsubscribe(fn);
  ch.publish();
  const second = ch.unsubscribe(fn);
  ch.publish();
  const third = ch.unsubscribe(fn);
  return { calls: counts.length, first, second, third, hasAfter: ch.hasSubscribers };
});

// publish uses the subscriber list as it was when publication began.
add(() => {
  const events = [];
  const ch = dc.channel('mutation-during-publish');
  const second = () => events.push('second');
  const added = () => events.push('added');
  const first = (message) => {
    events.push('first');
    events.push('unsubscribe:' + ch.unsubscribe(second));
    if (message === 'first') ch.subscribe(added);
  };
  ch.subscribe(first);
  ch.subscribe(second);
  ch.publish('first');
  events.push('between');
  ch.publish('second');
  const cleanup = [ch.unsubscribe(first), ch.unsubscribe(added)];
  return { events, cleanup, hasAfter: ch.hasSubscribers };
});

// A throwing subscriber neither stops publication nor makes publish throw;
// the exception reaches uncaughtException after publish returns.
add(async () => {
  const events = [];
  const ch = dc.channel('throwing-subscriber');
  const first = () => { events.push('first'); throw new Error('first boom'); };
  const middle = () => events.push('middle');
  const last = () => { events.push('last'); throw new Error('last boom'); };
  ch.subscribe(first);
  ch.subscribe(middle);
  ch.subscribe(last);
  const captured = await captureUncaught(() => {
    const returned = ch.publish('message');
    events.push('after-publish');
    return returned;
  });
  const cleanup = [ch.unsubscribe(first), ch.unsubscribe(middle), ch.unsubscribe(last)];
  return { events, captured, cleanup };
});

// Coded argument-validation errors.
add(() => {
  const tracing = dc.tracingChannel('validation-tracing');
  tracing.subscribe({ start: () => {} });
  return [
    attempt(() => dc.channel(1)),
    attempt(() => dc.channel(null)),
    attempt(() => dc.channel({})),
    attempt(() => dc.channel('validation').subscribe(null)),
    attempt(() => dc.subscribe('validation', 'not a function')),
    attempt(() => dc.tracingChannel(1)),
    attempt(() => dc.tracingChannel({ start: 1 })),
    attempt(() => dc.boundedChannel(1)),
    attempt(() => dc.boundedChannel({ start: dc.channel('validation-start'), end: 1 })),
    attempt(() => tracing.traceCallback(() => {}, -1, {}, null, 'not a function')),
  ];
});

// The exported Channel constructor, including construction with no name.
add(() => {
  const beforeUndefined = attempt(() => dc.channel(undefined));
  const direct = new dc.Channel();
  const numeric = new dc.Channel(42);
  const active = dc.channel('active-instance');
  active.subscribe(() => {});
  const result = {
    beforeUndefined,
    directNameType: typeof direct.name,
    directInstance: direct instanceof dc.Channel,
    directHasSubscribers: direct.hasSubscribers,
    undefinedChannelIsDirect: dc.channel(undefined) === direct,
    numericName: numeric.name,
    numericChannelSame: dc.channel(42) === numeric,
    activeInstance: active instanceof dc.Channel,
    activePrototypeIsChannelPrototype: Object.getPrototypeOf(active) === dc.Channel.prototype,
  };
  active.unsubscribe(() => {});
  return result;
});

// bindStore and runStores with a store, a this value and arguments.
add(() => {
  const store = new AsyncLocalStorage();
  const ch = dc.channel('bind-basic');
  const publications = [];
  const subscriber = (message, name) => publications.push([show(message), name, show(store.getStore())]);
  ch.subscribe(subscriber);
  const bindReturn = ch.bindStore(store);
  const hasBound = ch.hasSubscribers;
  const thisValue = { marker: 'this' };
  const runResult = ch.runStores({ input: 1 }, function runTarget(first, second) {
    return {
      store: show(store.getStore()),
      thisIsThisValue: this === thisValue,
      args: [first, second],
      hasInside: ch.hasSubscribers,
    };
  }, thisValue, 'a', 'b');
  const afterStore = store.getStore();
  const unbind = ch.unbindStore(store);
  const unbindAgain = ch.unbindStore(store);
  const unsubscribe = ch.unsubscribe(subscriber);
  const hasAfter = ch.hasSubscribers;
  return { publications, bindReturn, hasBound, runResult, afterStore, unbind, unbindAgain, unsubscribe, hasAfter };
});

// Transforms run in binding order for every run, including nested runs.
add(() => {
  const first = new AsyncLocalStorage();
  const second = new AsyncLocalStorage();
  const ch = dc.channel('bind-transforms');
  const events = [];
  ch.subscribe((message) => events.push(['publish', show(message), show(first.getStore()), show(second.getStore())]));
  ch.bindStore(first, (data) => ({ ...data, first: (data.first || 0) + 1 }));
  ch.bindStore(second, (data) => ({ ...data, second: (data.second || 0) + 10 }));
  const result = ch.runStores({ outer: true }, () => {
    const outer = [show(first.getStore()), show(second.getStore())];
    const inner = ch.runStores({ inner: true }, () => [show(first.getStore()), show(second.getStore())]);
    return { outer, inner, afterInner: [show(first.getStore()), show(second.getStore())] };
  });
  const unbinds = [ch.unbindStore(first), ch.unbindStore(second)];
  return { events, result, unbinds, after: [show(first.getStore()), show(second.getStore())] };
});

// A throwing transform skips its store, is reported uncaught, and does not
// stop publication or the callback.
add(async () => {
  const store = new AsyncLocalStorage();
  const ch = dc.channel('bind-throwing-transform');
  const publications = [];
  ch.subscribe((message) => publications.push([show(message), show(store.getStore())]));
  ch.bindStore(store, () => { throw new Error('transform boom'); });
  const captured = await captureUncaught(() => ch.runStores({ input: 1 }, () => ({
    storeInside: show(store.getStore()),
    returned: true,
  })));
  const unbind = ch.unbindStore(store);
  return { publications, captured, unbind, after: show(store.getStore()) };
});

// Binding the same store again replaces its transform without double-counting it.
add(() => {
  const store = new AsyncLocalStorage();
  const ch = dc.channel('bind-replace');
  ch.bindStore(store, (data) => ({ ...data, version: 'first' }));
  ch.bindStore(store, (data) => ({ ...data, version: 'second' }));
  const result = ch.runStores({}, () => show(store.getStore()));
  const unbind = ch.unbindStore(store);
  return { result, unbind, hasAfter: ch.hasSubscribers };
});

// An inactive channel's runStores is only a function call.
add(() => {
  const store = new AsyncLocalStorage();
  const ch = dc.channel('inactive-run-stores');
  const thisValue = { marker: true };
  const result = ch.runStores({ input: 1 }, function target(arg) {
    return [show(store.getStore()), this === thisValue, arg, ch.hasSubscribers];
  }, thisValue, 'argument');
  return { result, hasAfter: ch.hasSubscribers };
});

// boundedChannel from a name and from channel objects.
add(() => {
  const named = dc.boundedChannel('bounded-surface');
  const parts = {
    start: dc.channel('object-bounded-start'),
    end: dc.channel('object-bounded-end'),
  };
  const objectForm = dc.boundedChannel(parts);
  return {
    instance: named instanceof dc.BoundedChannel,
    keys: Object.keys(named),
    startName: named.start.name,
    endName: named.end.name,
    startIdentity: named.start === dc.channel('tracing:bounded-surface:start'),
    endIdentity: named.end === dc.channel('tracing:bounded-surface:end'),
    hasSubscribers: named.hasSubscribers,
    objectStart: objectForm.start === parts.start,
    objectEnd: objectForm.end === parts.end,
  };
});

// BoundedChannel.run publishes start and end around the function.
add(() => {
  const events = [];
  const bounded = dc.boundedChannel('bounded-run');
  const handlers = {
    start: (message, name) => events.push(['start', snapshot(message), String(name)]),
    end: (message, name) => events.push(['end', snapshot(message), String(name)]),
  };
  bounded.subscribe(handlers);
  const context = { input: 1 };
  const thisValue = { marker: true };
  const result = bounded.run(context, function target(first, second) {
    events.push(['fn', this === thisValue, first, second]);
    return 'returned';
  }, thisValue, 'a', 'b');
  const unsubscribe = bounded.unsubscribe(handlers);
  return { events, result, context: snapshot(context), unsubscribe, hasAfter: bounded.hasSubscribers };
});

// Partial bounded subscriptions receive only their half of the window.
add(() => {
  const out = [];
  for (const which of ['start', 'end']) {
    const events = [];
    const bounded = dc.boundedChannel('bounded-partial-' + which);
    const handlers = {
      start: (message) => events.push(['start', snapshot(message)]),
      end: (message) => events.push(['end', snapshot(message)]),
    };
    bounded.subscribe({ [which]: handlers[which] });
    const result = bounded.run({ which }, () => 'returned');
    const unsubscribeCorrect = bounded.unsubscribe({ [which]: handlers[which] });
    out.push({ which, events, result, unsubscribeCorrect, hasAfter: bounded.hasSubscribers });
  }
  return out;
});

// A throwing function still gets the end publication; bounded channels have
// no error channel.
add(() => {
  const events = [];
  const bounded = dc.boundedChannel('bounded-throw');
  const handlers = {
    start: (message) => events.push(['start', snapshot(message)]),
    end: (message) => events.push(['end', snapshot(message)]),
  };
  bounded.subscribe(handlers);
  const thrown = attempt(() => bounded.run({ input: 1 }, () => { throw new Error('bounded boom'); }));
  const unsubscribe = bounded.unsubscribe(handlers);
  return { events, thrown, unsubscribe };
});

// tracingChannel from a name and from channel objects.
add(() => {
  const named = dc.tracingChannel('trace-surface');
  const parts = {
    start: dc.channel('object-trace-start'),
    end: dc.channel('object-trace-end'),
    asyncStart: dc.channel('object-trace-async-start'),
    asyncEnd: dc.channel('object-trace-async-end'),
    error: dc.channel('object-trace-error'),
  };
  const objectForm = dc.tracingChannel(parts);
  return {
    keys: Object.keys(named),
    constructorName: named.constructor && named.constructor.name,
    names: [named.start.name, named.end.name, named.asyncStart.name, named.asyncEnd.name, named.error.name],
    identities: [
      named.start === dc.channel('tracing:trace-surface:start'),
      named.end === dc.channel('tracing:trace-surface:end'),
      named.asyncStart === dc.channel('tracing:trace-surface:asyncStart'),
      named.asyncEnd === dc.channel('tracing:trace-surface:asyncEnd'),
      named.error === dc.channel('tracing:trace-surface:error'),
    ],
    objectIdentities: [
      objectForm.start === parts.start,
      objectForm.end === parts.end,
      objectForm.asyncStart === parts.asyncStart,
      objectForm.asyncEnd === parts.asyncEnd,
      objectForm.error === parts.error,
    ],
    hasSubscribers: named.hasSubscribers,
  };
});

// Partial tracing subscriptions and unsubscriptions.
add(() => {
  const tracing = dc.tracingChannel('trace-partials');
  const start = () => {};
  const end = () => {};
  const error = () => {};
  const initial = tracing.hasSubscribers;
  const subscribeStart = tracing.subscribe({ start });
  const afterStart = [tracing.hasSubscribers, tracing.start.hasSubscribers, tracing.end.hasSubscribers, tracing.error.hasSubscribers];
  const unsubscribeMissingEnd = tracing.unsubscribe({ end });
  const unsubscribeStart = tracing.unsubscribe({ start });
  const afterStartRemoval = tracing.hasSubscribers;
  const subscribeError = tracing.subscribe({ error });
  const errorHas = [tracing.hasSubscribers, tracing.error.hasSubscribers];
  const unsubscribeError = tracing.unsubscribe({ error });
  const invalid = attempt(() => tracing.subscribe({ end: 1 }));
  return {
    initial,
    subscribeStart,
    afterStart,
    unsubscribeMissingEnd,
    unsubscribeStart,
    afterStartRemoval,
    subscribeError,
    errorHas,
    unsubscribeError,
    invalid,
    endHandlerUnused: end === end,
  };
});

// traceSync success: events, context, this value and arguments.
add(() => {
  const events = [];
  const tracing = dc.tracingChannel('trace-sync-ok');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const context = { input: 1 };
  const thisValue = { marker: true };
  const result = tracing.traceSync(function target(first, second) {
    events.push(['fn', this === thisValue, first, second]);
    return 'sync-result';
  }, context, thisValue, 'a', 'b');
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, result, context: snapshot(context), unsubscribe };
});

// traceSync throw: error is published before end and then rethrown.
add(() => {
  const events = [];
  const tracing = dc.tracingChannel('trace-sync-throw');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const context = { input: 1 };
  const thrown = attempt(() => tracing.traceSync(() => { throw new Error('sync boom'); }, context));
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, thrown, context: snapshot(context), unsubscribe };
});

// tracePromise fulfillment.
add(async () => {
  const events = [];
  const tracing = dc.tracingChannel('trace-promise-ok');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const context = { input: 1 };
  const thisValue = { marker: true };
  const result = await tracing.tracePromise(function target(arg) {
    events.push(['fn', this === thisValue, arg]);
    return Promise.resolve('promise-result');
  }, context, thisValue, 'argument');
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, result, context: snapshot(context), unsubscribe };
});

// tracePromise rejection: error is published before the async window.
add(async () => {
  const events = [];
  const tracing = dc.tracingChannel('trace-promise-reject');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const context = { input: 1 };
  const rejection = await tracing.tracePromise(() => Promise.reject(new Error('promise boom')), context)
    .then((value) => ({ fulfilled: show(value) }), (error) => ({ rejected: errorInfo(error) }));
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, rejection, context: snapshot(context), unsubscribe };
});

// tracePromise synchronous throw.
add(() => {
  const events = [];
  const tracing = dc.tracingChannel('trace-promise-throw');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const context = { input: 1 };
  const thrown = attempt(() => tracing.tracePromise(() => { throw new Error('promise sync boom'); }, context));
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, thrown, context: snapshot(context), unsubscribe };
});

// tracePromise of a non-thenable warns and publishes no async window.
add(async () => {
  const events = [];
  const tracing = dc.tracingChannel('trace-promise-non-thenable');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  function namedFunction() { return 42; }
  const captured = await captureWarnings(() => tracing.tracePromise(namedFunction, { input: 1 }));
  const fastPath = await captureWarnings(() => dc.tracingChannel('trace-promise-fast-path').tracePromise(function anonymousFastPath() { return 43; }));
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, captured, fastPath, unsubscribe };
});

// traceCallback with a successful callback invoked synchronously.
add(() => {
  const events = [];
  const tracing = dc.tracingChannel('trace-callback-sync-ok');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const context = { input: 1 };
  const functionThis = { marker: 'fn' };
  const callbackThis = { marker: 'cb' };
  function original(error, result) {
    events.push(['original', this === callbackThis, error, result]);
    return 'original-return';
  }
  const result = tracing.traceCallback(function target(label, callback) {
    events.push(['fn', this === functionThis, label, typeof callback]);
    return callback.call(callbackThis, null, 'callback-result');
  }, -1, context, functionThis, 'label', original);
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, result, context: snapshot(context), unsubscribe };
});

// traceCallback with a callback invoked in a later microtask.
add(async () => {
  const events = [];
  const tracing = dc.tracingChannel('trace-callback-async-ok');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const context = { input: 1 };
  function original(error, result) {
    events.push(['original', error, result]);
  }
  const returned = tracing.traceCallback((label, callback) => {
    queueMicrotask(() => callback(null, 'async-callback-result'));
    return 'function-return';
  }, -1, context, undefined, 'label', original);
  await null;
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, returned, context: snapshot(context), unsubscribe };
});

// traceCallback with an error passed to the callback.
add(() => {
  const events = [];
  const tracing = dc.tracingChannel('trace-callback-error');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const context = { input: 1 };
  function original(error, result) {
    events.push(['original', error && error.message, result]);
    return 'original-return';
  }
  const returned = tracing.traceCallback((label, callback) => callback(new Error('callback boom'), 'ignored'), -1, context, undefined, 'label', original);
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, returned, context: snapshot(context), unsubscribe };
});

// traceCallback when the traced function itself throws.
add(() => {
  const events = [];
  const tracing = dc.tracingChannel('trace-callback-throw');
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const context = { input: 1 };
  function original() {}
  const thrown = attempt(() => tracing.traceCallback(() => { throw new Error('traced boom'); }, -1, context, undefined, 'label', original));
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, thrown, context: snapshot(context), unsubscribe };
});

// The object form of tracingChannel traces through the supplied channels.
add(() => {
  const events = [];
  const parts = {
    start: dc.channel('object-trace-run-start'),
    end: dc.channel('object-trace-run-end'),
    asyncStart: dc.channel('object-trace-run-async-start'),
    asyncEnd: dc.channel('object-trace-run-async-end'),
    error: dc.channel('object-trace-run-error'),
  };
  const tracing = dc.tracingChannel(parts);
  const handlers = traceHandlers(events);
  tracing.subscribe(handlers);
  const result = tracing.traceSync(() => 'object-result', { input: 1 });
  const unsubscribe = tracing.unsubscribe(handlers);
  return { events, result, unsubscribe };
});

// Bound stores apply independently to the call and continuation windows.
add(async () => {
  const store = new AsyncLocalStorage();
  const events = [];
  const tracing = dc.tracingChannel('trace-stores');
  for (const type of ['start', 'end', 'asyncStart', 'asyncEnd']) {
    tracing[type].subscribe((message) => events.push([type, show(store.getStore())]));
  }
  tracing.start.bindStore(store, (data) => ({ ...data, call: true }));
  tracing.asyncStart.bindStore(store, (data) => ({ ...data, async: true }));
  const result = await tracing.tracePromise(() => Promise.resolve('store-result'), { input: 1 });
  const unbinds = [tracing.start.unbindStore(store), tracing.asyncStart.unbindStore(store)];
  return { events, result, unbinds, after: show(store.getStore()) };
});

// The public disposable scopes: Channel.withStoreScope enters the stores at
// creation and restores them on disposal; BoundedChannel.withScope publishes
// start at creation and end on disposal. Double disposal is harmless.
add(() => {
  const store = new AsyncLocalStorage();
  const ch = dc.channel('with-store-scope');
  const publications = [];
  ch.subscribe((message) => publications.push([show(message), show(store.getStore())]));
  ch.bindStore(store, (data) => ({ ...data, transformed: true }));
  const before = show(store.getStore());
  const scope = ch.withStoreScope({ input: 1 });
  const during = show(store.getStore());
  const ctorName = scope.constructor && scope.constructor.name;
  const disposeReturn = scope[Symbol.dispose]();
  const after = show(store.getStore());
  const disposeAgain = scope[Symbol.dispose]();

  const events = [];
  const bounded = dc.boundedChannel('with-scope-bounded');
  bounded.subscribe({
    start: (message, name) => events.push(['start', snapshot(message), String(name)]),
    end: (message, name) => events.push(['end', snapshot(message), String(name)]),
  });
  const bscope = bounded.withScope({ input: 2 });
  events.push(['inside', show(store.getStore())]);
  const bctorName = bscope.constructor && bscope.constructor.name;
  bscope[Symbol.dispose]();
  bscope[Symbol.dispose]();
  const unbind = ch.unbindStore(store);
  return { before, during, after, ctorName, bctorName, disposeReturn, disposeAgain, publications, events, unbind };
});

module.exports = cases;
