package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func systemUpdateProxy(request *http.Request) *url.URL {
	ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
	defer cancel()
	address, exceptions, ok := systemNetworkProxy(ctx)
	return macUpdateProxy(request.URL.Hostname(), address, exceptions, ok)
}

func macUpdateProxy(host, address string, exceptions []string, enabled bool) *url.URL {
	if !enabled || loopback(host) || strings.EqualFold(host, "localhost") || networkBypasses(strings.ToLower(host), exceptions) {
		return nil
	}
	proxy, valid := parseNetworkProxy(address)
	if !valid {
		return nil
	}
	return proxy
}
