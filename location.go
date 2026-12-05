package ramune

import (
	"encoding/json"
	"fmt"
)

// WithLocation gives the runtime's environment a URL, as a page or a worker
// has one: globalThis.location reports it as a WorkerLocation, fetch() and
// Request resolve relative URLs against it, and its origin is the origin of
// the runtime's blob: URLs and BroadcastChannel messages. href must be an
// absolute http or https URL; New returns an error otherwise, and when the
// runtime has no web platform layer (NodeCompat, WithWinterTC or WithFetch).
// Without WithLocation the environment has an opaque origin, which
// serializes as "null", and no location.
func WithLocation(href string) Option {
	return func(c *config) { c.location = &href }
}

// resolveLocation checks the URL WithLocation gave and keeps its
// serialization in c.locationHref.
func (c *config) resolveLocation() error {
	if c.location == nil {
		return nil
	}
	if !c.webPlatform() {
		return fmt.Errorf("ramune: WithLocation needs the web platform layer: add NodeCompat(), WithWinterTC() or WithFetch()")
	}
	u, err := parseWhatwgURL(*c.location, nil)
	if err != nil {
		return fmt.Errorf("ramune: WithLocation: %q is not an absolute URL", *c.location)
	}
	if u.scheme != "http" && u.scheme != "https" {
		return fmt.Errorf("ramune: WithLocation: %q is not an http or https URL", *c.location)
	}
	c.locationHref = u.serialize()
	return nil
}

// installLocation defines the environment's creation URL and origin for the
// polyfills, and globalThis.location when href is not empty. It runs after
// installWebURL, whose parser it uses.
func (r *Runtime) installLocation(href string) error {
	arg := "null"
	if href != "" {
		quoted, err := json.Marshal(href)
		if err != nil {
			return err
		}
		arg = string(quoted)
	}
	return r.execLocked(locationJSSource + "(" + arg + ");")
}

const locationJSSource = `(function(href) {
'use strict';
var internal = globalThis.__ramuneWebInternal;
var record = href === null ? null : Object.freeze(internal.parseURL(href, null));

// The URL record of the creation URL of the environment scripts run in, or
// null without one. https://html.spec.whatwg.org/#concept-environment-creation-url
internal.creationURL = function() { return record; };
// The serialization of the environment's origin: that of its creation URL,
// or "null", which serializes an opaque origin.
// https://html.spec.whatwg.org/#concept-settings-object-origin
internal.environmentOrigin = function() { return record === null ? 'null' : record.origin; };
if (record === null) return;

// https://html.spec.whatwg.org/multipage/workers.html#worker-locations
var locations = new WeakSet();
function brand(self) {
	if (!locations.has(self)) throw new TypeError('Illegal invocation');
	return record;
}
var WorkerLocation = function WorkerLocation() {
	throw new TypeError('Illegal constructor');
};
var proto = WorkerLocation.prototype;
Object.defineProperty(WorkerLocation, 'prototype', { writable: false, enumerable: false, configurable: false });
var getters = {
	href: function(url) { return url.href; },
	origin: function(url) { return url.origin; },
	protocol: function(url) { return url.scheme + ':'; },
	host: function(url) {
		if (url.host === null) return '';
		return url.port === null ? url.host : url.host + ':' + url.port;
	},
	hostname: function(url) { return url.host === null ? '' : url.host; },
	port: function(url) { return url.port === null ? '' : String(url.port); },
	pathname: function(url) { return url.pathname; },
	search: function(url) { return url.query === null || url.query === '' ? '' : '?' + url.query; },
	hash: function(url) { return url.fragment === null || url.fragment === '' ? '' : '#' + url.fragment; }
};
Object.keys(getters).forEach(function(name) {
	var steps = getters[name];
	// Method definitions, so that like Web IDL's built-in functions they are
	// no constructors.
	var get = ({ get() { return steps(brand(this)); } }).get;
	Object.defineProperty(get, 'name', { value: 'get ' + name });
	Object.defineProperty(proto, name, { get: get, set: undefined, enumerable: true, configurable: true });
});
// The stringifier of href.
var toString = ({ toString() { return brand(this).href; } }).toString;
Object.defineProperty(proto, 'toString', { value: toString, writable: true, enumerable: true, configurable: true });
Object.defineProperty(proto, Symbol.toStringTag, { value: 'WorkerLocation', writable: false, enumerable: false, configurable: true });
Object.defineProperty(globalThis, 'WorkerLocation', { value: WorkerLocation, writable: true, enumerable: false, configurable: true });

var location = Object.create(proto);
locations.add(location);
// A Web IDL attribute of the global: undefined or null as this stands for
// the global, and any other object is not one.
var getLocation = { get location() {
	if (this !== undefined && this !== null && this !== globalThis) throw new TypeError('Illegal invocation');
	return location;
} };
Object.defineProperty(globalThis, 'location', {
	get: Object.getOwnPropertyDescriptor(getLocation, 'location').get,
	set: undefined, enumerable: true, configurable: true
});
})`
