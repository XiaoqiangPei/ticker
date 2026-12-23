package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/achannarasappa/ticker/v5/internal/cnsymbol"
	"github.com/achannarasappa/ticker/v5/internal/monitor/yahoo/unary"
	"github.com/spf13/cobra"
)

//nolint:gochecknoglobals
var quoteCmd = &cobra.Command{
	Use:   "quote <代码> [代码...]",
	Short: "一次性查询股票当前价格与当日最高/最低点位（终端打印，不进监听列表）",
	Long: "一次性查询一只或多只 A 股的实时快照：当前价、涨跌幅、今开、当日最高/最低、\n" +
		"昨收、成交量与成交额，打印到终端后退出。不会写入配置，也不依赖 watchlist。\n\n" +
		"代码支持 600198.SH / 000001.SZ / 430047.BJ 或裸代码 600198（自动判断沪/深/北），\n" +
		"多个代码空格分隔，例如：\n" +
		"  ticker-cn quote 600519\n" +
		"  ticker-cn quote 600519 000001 300750",
	Args: cobra.MinimumNArgs(1),
	Run:  runQuote,
}

// runQuote 拉取一次性行情快照并打印
func runQuote(_ *cobra.Command, args []string) {
	symbols := make([]string, 0, len(args))

	for _, arg := range args {
		symbol, err := cnsymbol.Canonical(arg)
		if err != nil {
			fmt.Println("quote", err)
			os.Exit(1)
		}

		symbols = append(symbols, symbol)
	}

	quotes, err := unary.GetQuotesCnDirect(symbols)
	if err != nil {
		fmt.Printf("查询行情失败: %v\n", err)
		os.Exit(1)
	}

	if len(quotes) == 0 {
		fmt.Printf("没有查到这些股票的行情: %s\n", strings.Join(symbols, " "))
		os.Exit(1)
	}

	for _, q := range quotes {
		printQuote(q)
	}
}

// printQuote 打印单只股票的快照（仅 A 股源，价格单位为元）
func printQuote(q unary.ResponseQuote) {
	name := q.ShortName
	if name == "" {
		name = q.Symbol
	}

	state := "交易中"
	if q.MarketState != "REGULAR" {
		state = "已收盘"
	}

	fmt.Printf("%s (%s)  %s\n", name, q.Symbol, state)
	fmt.Printf("  当前价   %s\n", formatQuotePrice(q.RegularMarketPrice.Raw, q.RegularMarketPreviousClose.Raw))
	fmt.Printf("  涨跌     %s\n", formatQuoteChange(q.RegularMarketChange.Raw, q.RegularMarketChangePercent.Raw))
	fmt.Printf("  今开     %.2f\n", q.RegularMarketOpen.Raw)
	fmt.Printf("  最高     %.2f\n", q.RegularMarketDayHigh.Raw)
	fmt.Printf("  最低     %.2f\n", q.RegularMarketDayLow.Raw)
	fmt.Printf("  昨收     %.2f\n", q.RegularMarketPreviousClose.Raw)

	if q.RegularMarketVolume.Raw > 0 {
		fmt.Printf("  成交量   %s\n", formatQuoteVolume(q.RegularMarketVolume.Raw))
	}

	if q.MarketCap.Raw > 0 {
		fmt.Printf("  总市值   %.0f 亿\n", q.MarketCap.Raw/1e8)
	}
}

// formatQuotePrice renders the current price, showing the day range position
// as a percentage between low and high when both ends are known.
func formatQuotePrice(price, prevClose float64) string {
	s := fmt.Sprintf("%.2f", price)
	if prevClose > 0 {
		s += fmt.Sprintf("  (昨收 %.2f)", prevClose)
	}

	return s
}

// formatQuoteChange renders the absolute and percent change, red/green
// semantics are left to the reader; direction is marked with +/-.
func formatQuoteChange(change, changePercent float64) string {
	return fmt.Sprintf("%+.2f (%+.2f%%)", change, changePercent)
}

// formatQuoteVolume renders share volume in 万手/亿股 style units.
func formatQuoteVolume(shares float64) string {
	switch {
	case shares >= 1e8:
		return fmt.Sprintf("%.2f 亿股", shares/1e8)
	case shares >= 1e4:
		return fmt.Sprintf("%.2f 万股", shares/1e4)
	default:
		return fmt.Sprintf("%.0f 股", shares)
	}
}

//nolint:gochecknoinits
func init() {
	rootCmd.AddCommand(quoteCmd)
}
