//go:build !windows && !darwin

package main

import (
	"net/http"
	"net/url"
)

func systemUpdateProxy(*http.Request) *url.URL { return nil }
