//go:build !darwin

package ramune

func darwinResolverConfig() (dnsResolverConfig, bool) {
	return dnsResolverConfig{}, false
}
