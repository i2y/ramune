package ramune_test

import (
	"strings"
	"testing"
)

func TestDNSLookup(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.EvalAsync(`
		(async function() {
			var dns = require('dns');
			var result = await dns.promises.lookup('localhost');
			return result.address;
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s := v.String()
	if s != "127.0.0.1" && s != "::1" {
		t.Fatalf("expected 127.0.0.1 or ::1, got %q", s)
	}
}

func TestDNSResolve(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.EvalAsync(`
		(async function() {
			var dns = require('dns');
			try {
				var addrs = await dns.promises.resolve('localhost');
				return JSON.stringify(addrs);
			} catch (e) { return e.code; }
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s := v.String()
	if !strings.Contains(s, "127.0.0.1") && !strings.Contains(s, "::1") && s != "ENODATA" && s != "ENOTFOUND" && s != "ETIMEOUT" {
		t.Fatalf("expected a localhost address or a resolver error, got %q", s)
	}
}

func TestDNSPromises(t *testing.T) { TestDNSLookup(t) }

func TestDNSResolveRRType(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`
		(function() {
			var dns = require('dns');
			var p = require('dns').promises;
			var q = require('dns/promises');
			return String(typeof dns.Resolver === 'function' &&
				typeof dns.lookupService === 'function' &&
				typeof dns.setServers === 'function' &&
				typeof dns.getServers === 'function' &&
				typeof dns.resolve4 === 'function' &&
				typeof dns.resolve6 === 'function' &&
				typeof dns.resolveMx === 'function' &&
				typeof dns.resolveTxt === 'function' &&
				typeof dns.resolveCname === 'function' &&
				typeof dns.resolveNs === 'function' &&
				typeof dns.resolveSrv === 'function' &&
				typeof dns.resolveCaa === 'function' &&
				typeof dns.resolveNaptr === 'function' &&
				typeof dns.resolveSoa === 'function' &&
				typeof dns.resolveAny === 'function' &&
				typeof dns.resolveTlsa === 'function' &&
				typeof dns.reverse === 'function' &&
				typeof p.resolve4 === 'function' &&
				typeof q.Resolver === 'function');
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if s := v.String(); s != "true" {
		t.Fatalf("expected true, got %q", s)
	}
}
