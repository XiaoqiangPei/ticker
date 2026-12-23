package alerts

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestSendServerChanEncodesFormAndChecksResponse(t *testing.T) {
	const message = "大唐电信 现价 6.88 元，跌破 7.00（A&B）"

	var request *http.Request
	manager := &Manager{
		client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			request = req
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"code":0}`)),
				Header:     make(http.Header),
				Request:    req,
			}, nil
		})},
	}

	if err := manager.sendServerChan("SCT_TEST", message); err != nil {
		t.Fatalf("sendServerChan() error = %v", err)
	}

	if request == nil {
		t.Fatal("sendServerChan() did not make a request")
	}

	if got := request.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
		t.Fatalf("Content-Type = %q, want application/x-www-form-urlencoded", got)
	}

	if err := request.ParseForm(); err != nil {
		t.Fatalf("ParseForm() error = %v", err)
	}

	if got := request.Form.Get("title"); got != "股价提醒" {
		t.Fatalf("title = %q, want 股价提醒", got)
	}

	if got := request.Form.Get("desp"); got != message {
		t.Fatalf("desp = %q, want %q", got, message)
	}
}

func TestSendServerChanReturnsAPIError(t *testing.T) {
	manager := &Manager{
		client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"code":40001,"message":"invalid key"}`)),
				Header:     make(http.Header),
				Request:    req,
			}, nil
		})},
	}

	if err := manager.sendServerChan("SCT_TEST", "test"); err == nil {
		t.Fatal("sendServerChan() error = nil, want API error")
	}
}
