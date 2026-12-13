package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fixturePriceCatalog = `{"success":true,"data":[{"model_name":"fixture","payable":{"input_cny_per_million":0}}]}`

func TestPricesConsumeRouterCapabilityBenchmark(t *testing.T) {
	host := &server{}
	host.cloudTransport = accountTransport(func(*http.Request) (*http.Response, error) {
		return cloudFixture(`{"success":true,"data":[{"model_name":"gpt-6.3-astra","capability_benchmark":{"benchmark":"Artificial Analysis Intelligence Index v5.0.2","score":64.0301395661311,"observed_at":"2026-12-13","source_url":"https://artificialanalysis.ai/models/gpt-6-3-astra","variants":[{"name":"GPT-6.3 Astra (Max)","score":64.0301395661311}]} }]}`), nil
	})
	out := httptest.NewRecorder()
	host.modelPrices(out, httptest.NewRequest(http.MethodGet, "/runtime/billing/prices", nil))
	var response struct {
		Models []struct {
			Benchmark json.RawMessage `json:"capability_benchmark"`
		} `json:"models"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Models) != 1 || !strings.Contains(string(response.Models[0].Benchmark), "64.0301395661311") {
		t.Fatalf("Router capability benchmark was not consumed: %s", out.Body)
	}
}

func TestPricesFallbackUsesOfficialSitesWithoutCredentials(t *testing.T) {
	for _, preferred := range []string{billingSite, "https://acu.best"} {
		t.Run(preferred, func(t *testing.T) {
			host := &server{}
			host.account.view.Site = preferred
			host.account.bearer = "must-not-send"
			var sites []string
			host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
				sites = append(sites, r.URL.Scheme+"://"+r.URL.Host)
				if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("public catalog received credentials")
				}
				if len(sites) == 1 {
					return nil, errors.New("offline")
				}
				return cloudFixture(fixturePriceCatalog), nil
			})
			out := httptest.NewRecorder()
			host.modelPrices(out, httptest.NewRequest("GET", "/runtime/billing/prices", nil))
			if len(sites) != 2 || sites[0] != preferred || sites[1] == preferred || !strings.Contains(out.Body.String(), "fixture") || strings.Contains(out.Body.String(), "warning") {
				t.Fatalf("%v: %s", sites, out.Body.String())
			}
		})
	}
}

func TestSlowPriceSiteDoesNotBlockAlternate(t *testing.T) {
	host := &server{}
	canceled := make(chan struct{})
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "console.acucompute.com" {
			<-r.Context().Done()
			close(canceled)
			return nil, r.Context().Err()
		}
		return cloudFixture(fixturePriceCatalog), nil
	})
	start := time.Now()
	out := httptest.NewRecorder()
	host.modelPrices(out, httptest.NewRequest("GET", "/runtime/billing/prices", nil))
	if time.Since(start) > 2*time.Second || !strings.Contains(out.Body.String(), "fixture") {
		t.Fatalf("slow fallback: %s", out.Body.String())
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("losing request was not canceled")
	}
}

func TestPricesPersistAndReadCacheWithoutWaitingForNetwork(t *testing.T) {
	file := filepath.Join(t.TempDir(), "model-prices.json")
	host := &server{}
	host.prices.File = file
	host.cloudTransport = accountTransport(func(*http.Request) (*http.Response, error) { return cloudFixture(fixturePriceCatalog), nil })
	host.modelPrices(httptest.NewRecorder(), httptest.NewRequest("GET", "/runtime/billing/prices", nil))
	restarted := &server{}
	restarted.prices.File = file
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	restarted.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "console.acucompute.com" {
			close(started)
		}
		<-release
		return nil, errors.New("offline")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan struct{})
	go func() {
		restarted.modelPrices(httptest.NewRecorder(), httptest.NewRequest("GET", "/runtime/billing/prices?refresh=1", nil).WithContext(ctx))
		close(finished)
	}()
	<-started
	out := httptest.NewRecorder()
	restarted.modelPrices(out, httptest.NewRequest("GET", "/runtime/billing/prices?cached=1", nil))
	if !strings.Contains(out.Body.String(), "fixture") {
		t.Fatal("restart lost persisted catalog")
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("canceled local request stuck")
	}
}

func TestPricesCoalesceConcurrentRefreshes(t *testing.T) {
	host := &server{}
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return cloudFixture(fixturePriceCatalog), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		host.modelPrices(httptest.NewRecorder(), httptest.NewRequest("GET", "/?refresh=1", nil).WithContext(ctx))
		close(done)
	}()
	<-started
	// A canceled caller must reuse the in-flight fetch, not launch another.
	cancel()
	<-done
	for i := 0; i < 10; i++ {
		host.modelPrices(httptest.NewRecorder(), httptest.NewRequest("GET", "/?refresh=1", nil).WithContext(ctx))
	}
	host.prices.Lock()
	refreshDone := host.prices.inflight
	host.prices.Unlock()
	close(release)
	<-refreshDone
	if calls.Load() != 1 {
		t.Fatalf("duplicate requests: %d", calls.Load())
	}
}

func TestPricesFollowThePublishedRuntimeCatalogOnEachRead(t *testing.T) {
	file := filepath.Join(t.TempDir(), "model-prices.json")
	host := &server{}
	host.prices.File = file
	var catalog atomic.Value
	transport := accountTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.RequestURI() != "/api/pricing?view=runtime" || r.Header.Get("Cache-Control") != "no-cache" {
			t.Errorf("expected a fresh Runtime catalog request, got %s %v", r.URL.RequestURI(), r.Header)
		}
		return cloudFixture(catalog.Load().(string)), nil
	})
	host.cloudTransport = transport

	type priceRow struct {
		Name    string `json:"model_name"`
		Payable struct {
			Output float64 `json:"output_cny_per_million"`
		} `json:"payable"`
	}
	check := func(t *testing.T, host *server, names []string, prices []float64, warning bool) {
		t.Helper()
		out := httptest.NewRecorder()
		host.modelPrices(out, httptest.NewRequest(http.MethodGet, "/runtime/billing/prices", nil))
		var got struct {
			Models  []priceRow `json:"models"`
			Warning string     `json:"warning"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		var gotNames []string
		var gotPrices []float64
		for _, row := range got.Models {
			gotNames = append(gotNames, row.Name)
			gotPrices = append(gotPrices, row.Payable.Output)
		}
		if got.Models == nil || !slices.Equal(gotNames, names) || !slices.Equal(gotPrices, prices) || (got.Warning != "") != warning {
			t.Fatalf("models = %v, prices = %v, warning wanted = %t, got %s", names, prices, warning, out.Body)
		}
	}

	// Console applies the published book's visibility field before returning data.
	catalog.Store(`{"success":true,"data":[{"model_name":"legacy","payable":{"output_cny_per_million":5}},{"model_name":"gpt-6.2-astra","payable":{"output_cny_per_million":10}}]}`)
	check(t, host, []string{"legacy", "gpt-6.2-astra"}, []float64{5, 10}, false)
	catalog.Store(`{"success":true,"data":[{"model_name":"legacy","payable":{"output_cny_per_million":6}}]}`)
	check(t, host, []string{"legacy"}, []float64{6}, false)

	catalog.Store(`{"success":false}`)
	check(t, host, []string{"legacy"}, []float64{6}, true)
	restarted := &server{cloudTransport: transport}
	restarted.prices.File = file
	check(t, restarted, []string{"legacy"}, []float64{6}, true)

	catalog.Store(`{"success":true,"data":[{"model_name":"legacy","payable":{"output_cny_per_million":6}},{"model_name":"gpt-6.2-astra","payable":{"output_cny_per_million":11}},{"model_name":"new","payable":{"output_cny_per_million":2}}]}`)
	check(t, restarted, []string{"legacy", "gpt-6.2-astra", "new"}, []float64{6, 11, 2}, false)
	catalog.Store(`{"success":true,"data":[]}`)
	check(t, restarted, nil, nil, false)
	catalog.Store(`{"success":false}`)
	check(t, restarted, nil, nil, true)
}

func TestInvalidPricesNeverReplaceGoodCatalog(t *testing.T) {
	for _, body := range []string{`{"success":true,"data":null}`, `{"success":true,"data":[{}]}`, `{"success":false,"data":[{"model_name":"bad"}]}`, `<html>verify</html>`} {
		host := &server{}
		host.prices.priceSnapshot = priceSnapshot{Models: []byte(`[{"model_name":"saved"}]`), Updated: time.Now().Unix()}
		host.cloudTransport = accountTransport(func(*http.Request) (*http.Response, error) { return cloudFixture(body), nil })
		out := httptest.NewRecorder()
		host.modelPrices(out, httptest.NewRequest("GET", "/?refresh=1", nil))
		if !strings.Contains(out.Body.String(), "saved") || !strings.Contains(out.Body.String(), "warning") {
			t.Fatal(out.Body.String())
		}
	}
}

func TestPricesIgnoreCorruptAndExpiredDiskCache(t *testing.T) {
	for _, body := range []string{`broken`, `{"models":[{"model_name":"old"}],"updatedAt":1}`, `{"models":[null],"updatedAt":1}`} {
		host := &server{}
		host.prices.File = filepath.Join(t.TempDir(), "prices.json")
		if err := os.WriteFile(host.prices.File, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		out := httptest.NewRecorder()
		host.modelPrices(out, httptest.NewRequest("GET", "/?cached=1", nil))
		if !strings.Contains(out.Body.String(), `"models":null`) {
			t.Fatal(out.Body.String())
		}
	}
}

func TestLivePublicPrices(t *testing.T) {
	if os.Getenv("ACU_PRICE_LIVE_ORIGIN") != "1" {
		t.Skip("explicit read-only origin probe")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:443")
	}
	defer transport.CloseIdleConnections()
	host := &server{cloudTransport: transport}
	models, err := host.fetchPrices(context.Background(), billingSite)
	if err != nil || !validPriceModels(models) {
		t.Fatalf("live catalog: %v", err)
	}
	t.Logf("validated real public catalog: %d bytes", len(models))
}
