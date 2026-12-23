package unary

// Mainland China fork: A-share symbols are routed to a mainland-accessible
// quote source (Tencent qt.gtimg.cn) instead of Yahoo Finance, whose services
// have been unreachable from mainland China since November 2021.
//
// Recognised A-share symbol forms:
//   - "600198.SH", "000001.SZ" (exchange suffixes, .SS accepted as .SH)
//   - bare 6-digit codes routed by prefix, e.g. "600519" (SH), "000001" (SZ),
//     "300311" (SZ ChiNext), "833171"/"430047" (BSE)
//
// All other symbols keep going to Yahoo Finance as before.

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/achannarasappa/ticker/v5/internal/cnsymbol"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// cnTencentSymbol maps an A-share symbol as written by the user (e.g.
// "300608.SZ" or bare "300608") to the symbol format used by the mainland
// quote source (e.g. "sz300608") and its canonical user-facing form.
func cnTencentSymbol(symbol string) (tencent string, user string, ok bool) {
	canonical, err := cnsymbol.Canonical(symbol)
	if err != nil {
		return "", "", false
	}

	return cnsymbol.Tencent(canonical), canonical, true
}

//nolint:gochecknoglobals
var cnQuoteTimeout = 8 * time.Second

// splitCnSymbols partitions symbols into A-share symbols and everything else.
// The returned cn slice holds the input symbols unchanged so results can be
// matched back by the echo of the requested symbol.
func splitCnSymbols(symbols []string) (cn []string, others []string) {
	cn = make([]string, 0)
	others = make([]string, 0, len(symbols))

	for _, symbol := range symbols {
		if _, _, ok := cnTencentSymbol(symbol); ok {
			cn = append(cn, symbol)

			continue
		}

		others = append(others, symbol)
	}

	return cn, others
}

// getQuotesCn fetches quotes for A-share symbols from the mainland source and
// returns them in the shared ResponseQuote shape so the existing transform
// pipeline can process them. Each quote echoes back the requested symbol.
func getQuotesCn(symbols []string) ([]ResponseQuote, error) {
	if len(symbols) == 0 {
		return []ResponseQuote{}, nil
	}

	tencentSymbols := make([]string, 0, len(symbols))
	tencentToUser := make(map[string]string, len(symbols))

	for _, symbol := range symbols {
		tencent, user, ok := cnTencentSymbol(symbol)
		if !ok {
			continue
		}

		if _, exists := tencentToUser[tencent]; exists {
			continue
		}

		tencentSymbols = append(tencentSymbols, tencent)
		tencentToUser[tencent] = user
	}

	if len(tencentSymbols) == 0 {
		return []ResponseQuote{}, nil
	}

	reqURL := "https://qt.gtimg.cn/q=" + strings.Join(tencentSymbols, ",")
	client := &http.Client{Timeout: cnQuoteTimeout}

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", defaultUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to make request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected response: %d", resp.StatusCode) //nolint:goerr113
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	// The mainland source returns GBK-encoded text for Chinese names.
	utf8Body, err := simplifiedchinese.GBK.NewDecoder().Bytes(raw)
	if err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return parseCnQuotes(string(utf8Body), tencentToUser), nil
}

// parseCnQuotes parses the "v_sh600519=\"1~贵州茅台~...\";" response body into
// ResponseQuote values keyed back to user-facing symbols.
func parseCnQuotes(body string, tencentToUser map[string]string) []ResponseQuote { //nolint:gocyclo
	quotes := make([]ResponseQuote, 0, len(tencentToUser))

	for _, line := range strings.Split(body, ";") {
		line = strings.TrimSpace(line)
		start := strings.Index(line, "v_")
		eq := strings.Index(line, "=")

		if start < 0 || eq < start+2 {
			continue
		}

		tencentSymbol := line[start+2 : eq]

		value := strings.TrimSpace(line[eq+1:])
		value = strings.Trim(value, `"`)

		// Skip control responses such as v_pv_none_match="1"
		user, requested := tencentToUser[tencentSymbol]
		if !requested || strings.HasPrefix(tencentSymbol, "pv_") {
			continue
		}

		parts := strings.Split(value, "~")
		if len(parts) < 38 {
			continue
		}

		quote := buildCnQuote(user, tencentSymbol, parts)
		quotes = append(quotes, quote)
	}

	return quotes
}

// buildCnQuote maps the position-indexed fields of a single quote line into a
// ResponseQuote. Field indices from the mainland source:
//
//	1 name, 2 code, 3 price, 4 prev close, 5 open, 31 change, 32 change percent,
//	33 high, 34 low, 36 volume (lots of 100 shares), 37 turnover (万),
//	44 float market cap (亿), 45 total market cap (亿)
func buildCnQuote(userSymbol, tencentSymbol string, parts []string) ResponseQuote {
	market := "sh"
	switch {
	case strings.HasPrefix(tencentSymbol, "sz"):
		market = "sz"
	case strings.HasPrefix(tencentSymbol, "bj"):
		market = "bj"
	}

	exchangeName := "SSE"
	if market == "sz" {
		exchangeName = "SZSE"
	}

	if market == "bj" {
		exchangeName = "BSE"
	}

	// Volume is reported in lots of 100 shares.
	volumeLots := cnFloat(parts, 36)

	// Total market cap is reported in units of 亿 (100 million).
	marketCapYi := cnFloat(parts, 45)

	return ResponseQuote{
		ShortName:     parts[1],
		Symbol:        userSymbol,
		MarketState:   cnMarketState(time.Now()),
		Currency:      "CNY",
		ExchangeName:  exchangeName,
		ExchangeDelay: 0,
		RegularMarketChange: ResponseFieldFloat{
			Raw: cnFloat(parts, 31),
		},
		RegularMarketChangePercent: ResponseFieldFloat{
			Raw: cnFloat(parts, 32),
		},
		RegularMarketPrice: ResponseFieldFloat{
			Raw: cnFloat(parts, 3),
		},
		RegularMarketPreviousClose: ResponseFieldFloat{
			Raw: cnFloat(parts, 4),
		},
		RegularMarketOpen: ResponseFieldFloat{
			Raw: cnFloat(parts, 5),
		},
		RegularMarketDayHigh: ResponseFieldFloat{
			Raw: cnFloat(parts, 33),
		},
		RegularMarketDayLow: ResponseFieldFloat{
			Raw: cnFloat(parts, 34),
		},
		RegularMarketVolume: ResponseFieldFloat{
			Raw: volumeLots * 100,
		},
		FiftyTwoWeekHigh: ResponseFieldFloat{},
		FiftyTwoWeekLow:  ResponseFieldFloat{},
		QuoteType:        "EQUITY",
		MarketCap: ResponseFieldFloat{
			Raw: marketCapYi * 100000000,
		},
	}
}

// cnMarketState reports whether the A-share market is in a trading session at
// the given time, using Beijing time (UTC+8, no DST).
func cnMarketState(t time.Time) string {
	beijing := t.In(time.FixedZone("CST", 8*60*60))

	weekday := beijing.Weekday()
	if weekday == time.Saturday || weekday == time.Sunday {
		return "CLOSED"
	}

	minuteOfDay := beijing.Hour()*60 + beijing.Minute()

	// Morning session incl. pre-open auction: 9:15–11:30, afternoon: 13:00–15:00
	if (minuteOfDay >= 9*60+15 && minuteOfDay < 11*60+30) ||
		(minuteOfDay >= 13*60 && minuteOfDay < 15*60) {
		return "REGULAR"
	}

	return "CLOSED"
}

// cnFloat reads a float field from the split quote line, tolerating missing or
// empty fields (e.g. suspended stocks).
func cnFloat(parts []string, index int) float64 {
	if index >= len(parts) {
		return 0
	}

	value, err := strconv.ParseFloat(strings.TrimSpace(parts[index]), 64)
	if err != nil {
		return 0
	}

	return value
}

// GetQuotesCnDirect fetches quotes for A-share symbols from the mainland
// source in one shot, for use by one-off CLI commands such as
// `ticker-cn quote` that need raw numbers without the monitor/cache stack.
func GetQuotesCnDirect(symbols []string) ([]ResponseQuote, error) {
	return getQuotesCn(symbols)
}

//nolint:unused // reserved for future per-symbol single quote fallback
var errCnQuoteNotFound = errors.New("quote not found in source response")
