package alerts

import (
	"io"
	"net/http"
	"strings"
	"testing"

	c "github.com/achannarasappa/ticker/v5/internal/common"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestSendServerChanUsesMessageTitleAndChecksResponse(t *testing.T) {
	const title = "大唐电信 ¥6.88 跌破7.00"
	const body = "大唐电信(600198.SH) 现价 6.88 元，已跌破 7.00（A&B）"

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

	if err := manager.sendServerChan("SCT_TEST", Message{Title: title, Body: body}); err != nil {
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

	if got := request.Form.Get("title"); got != title {
		t.Fatalf("title = %q, want %q", got, title)
	}

	if got := request.Form.Get("desp"); got != body {
		t.Fatalf("desp = %q, want %q", got, body)
	}
}

func TestSendServerChanTruncatesLongTitle(t *testing.T) {
	longTitle := strings.Repeat("涨", 40)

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

	if err := manager.sendServerChan("SCT_TEST", Message{Title: longTitle, Body: "test"}); err != nil {
		t.Fatalf("sendServerChan() error = %v", err)
	}

	if err := request.ParseForm(); err != nil {
		t.Fatalf("ParseForm() error = %v", err)
	}

	got := []rune(request.Form.Get("title"))
	if len(got) != serverChanTitleLimit {
		t.Fatalf("title rune count = %d, want %d", len(got), serverChanTitleLimit)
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

	if err := manager.sendServerChan("SCT_TEST", Message{Title: "t", Body: "test"}); err == nil {
		t.Fatal("sendServerChan() error = nil, want API error")
	}
}

func TestBuildMessageTitleCarriesNamePriceAndDirection(t *testing.T) {
	quote := c.AssetQuote{Name: "大唐电信", Symbol: "600198.SH"}

	msg := buildMessage(Alert{Symbol: "600198.SH", Below: 7}, quote, 6.88, "below")

	if msg.Title != "大唐电信 ¥6.88 跌破7.00" {
		t.Fatalf("Title = %q", msg.Title)
	}

	if msg.Body != "大唐电信(600198.SH) 现价 6.88 元，已跌破 7.00" {
		t.Fatalf("Body = %q", msg.Body)
	}
}

func TestBuildMessageTitleTruncatedToLimit(t *testing.T) {
	quote := c.AssetQuote{Name: strings.Repeat("超", 30), Symbol: "600198.SH"}

	msg := buildMessage(Alert{Symbol: "600198.SH", Above: 8.5, Note: "突破前高"}, quote, 8.6, "above")

	if got := len([]rune(msg.Title)); got != serverChanTitleLimit {
		t.Fatalf("Title rune count = %d, want %d", got, serverChanTitleLimit)
	}
}
