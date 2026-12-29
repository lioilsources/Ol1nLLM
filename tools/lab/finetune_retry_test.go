package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func fastRetries(t *testing.T) {
	t.Helper()
	old := retryDelays
	retryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { retryDelays = old })
}

func TestPutBlobRetriesGatewayErrors(t *testing.T) {
	fastRetries(t)
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	ft := NewFinetune(srv.URL, "id", "secret")
	if err := ft.PutBlob("0123456789abcdef", []byte("png")); err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
}

func TestPutBlobRefusalIsNotRetried(t *testing.T) {
	fastRetries(t)
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	ft := NewFinetune(srv.URL, "id", "secret")
	if err := ft.PutBlob("0123456789abcdef", []byte("png")); err == nil {
		t.Fatal("want error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestSendManifestGivesUpAfterRetries(t *testing.T) {
	fastRetries(t)
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(524)
	}))
	defer srv.Close()
	ft := NewFinetune(srv.URL, "id", "secret")
	if _, err := ft.SendManifest([]byte("{}")); err == nil {
		t.Fatal("want error")
	}
	if want := int32(len(retryDelays) + 1); calls != want {
		t.Fatalf("calls = %d, want %d", calls, want)
	}
}
