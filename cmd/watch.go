package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/achannarasappa/ticker/v5/internal/alerts"
	"github.com/achannarasappa/ticker/v5/internal/cli"
	"github.com/achannarasappa/ticker/v5/internal/cnsymbol"
	c "github.com/achannarasappa/ticker/v5/internal/common"
	mon "github.com/achannarasappa/ticker/v5/internal/monitor"
	"github.com/spf13/cobra"
)

//nolint:gochecknoglobals
var (
	watchConfigPath string
	watchInterval   int
)

//nolint:gochecknoglobals
var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "后台监听模式：不断拉行情并检查目标点位，到价发通知（无需打开界面）",
	Long: "后台监听模式。每 interval 秒拉一次行情并检查 alerts 里设置的目标点位，\n" +
		"到价后发通知（mac 本地通知 / webhook 企业微信机器人 / serverchan Server酱微信推送，见配置 notify: 段），\n" +
		"同时在终端打印。Ctrl+C 退出。",
	Run: runWatch,
}

//nolint:gochecknoinits
func init() {
	watchCmd.Flags().StringVar(&watchConfigPath, "config", "", "指定配置文件路径（默认 ~/.ticker.yaml）")
	watchCmd.Flags().IntVarP(&watchInterval, "interval", "i", 0, "刷新间隔秒数（默认取配置 interval，默认 5）")
	rootCmd.AddCommand(watchCmd)
}

func runWatch(_ *cobra.Command, _ []string) {
	dep := cli.GetDependencies()

	config, err := cli.GetConfig(dep, watchConfigPath, cli.Options{RefreshInterval: watchInterval})
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	ctx, err := cli.GetContext(dep, config)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	if len(ctx.Groups) == 0 {
		fmt.Println("配置里没有 watchlist，先运行 ticker-cn add 600198 添加要监听的股票")
		os.Exit(1)
	}

	// 提醒价对应的股票必须在 watchlist（或 lots）里，否则拿不到行情
	if !ensureAlertSymbolsInGroups(ctx, config.Alerts) {
		os.Exit(1)
	}

	monitor, err := mon.NewMonitor(mon.ConfigMonitor{
		RefreshInterval: config.RefreshInterval,
		TargetCurrency:  config.Currency,
		Logger:          ctx.Logger,
		Cache:           ctx.Cache,
		ConfigMonitorsYahoo: mon.ConfigMonitorsYahoo{
			BaseURL:           dep.MonitorYahooBaseURL,
			SessionRootURL:    dep.MonitorYahooSessionRootURL,
			SessionCrumbURL:   dep.MonitorYahooSessionCrumbURL,
			SessionConsentURL: dep.MonitorYahooSessionConsentURL,
		},
		ConfigMonitorPriceCoinbase: mon.ConfigMonitorPriceCoinbase{
			BaseURL:      dep.MonitorPriceCoinbaseBaseURL,
			StreamingURL: dep.MonitorPriceCoinbaseStreamingURL,
		},
	})
	if err != err {
		fmt.Println(err)
		os.Exit(1)
	}

	if err := monitor.SetAssetGroup(ctx.Groups[0], 1); err != nil {
		fmt.Println("取首次行情失败:", err)
		os.Exit(1)
	}

	manager := alerts.NewManager(config.Alerts, config.Notify)
	if !manager.HasAlerts() {
		fmt.Println("提示：配置里没有 alerts，watch 只会拉行情不会提醒。用 ticker-cn alert 600198 above 8.5 设置。")
	}

	fmt.Printf("watch 已启动：每 %d 秒刷新一次，监听 %s；Ctrl+C 退出\n",
		config.RefreshInterval, strings.Join(groupSymbols(ctx.Groups[0]), "、"))

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	defer monitor.Stop()

	checked := checkOnce(monitor, manager)
	if checked > 0 {
		checkOnce(monitor, manager)
	}

	tk := time.NewTicker(time.Duration(config.RefreshInterval) * time.Second)
	defer tk.Stop()

	for {
		select {
		case <-sigCtx.Done():
			fmt.Println("\nwatch 已退出")

			return
		case <-tk.C:
			checkOnce(monitor, manager)
		}
	}
}

// checkOnce 拉一次行情并检查所有提醒，返回本轮行情条数
func checkOnce(monitor *mon.Monitor, manager *alerts.Manager) int {
	quotes := monitor.GetAssetGroupQuote(true)
	messages := make([]string, 0)

	for _, q := range quotes.AssetQuotes {
		messages = append(messages, manager.Process(q)...)
	}

	for _, msg := range messages {
		fmt.Println("[提醒]", msg)
	}

	if len(messages) > 0 {
		manager.NotifyAll(messages)
	}

	return len(quotes.AssetQuotes)
}

// groupSymbols 汇总一个分组的所有符号
func groupSymbols(group c.AssetGroup) []string {
	out := make([]string, 0)
	for _, sbs := range group.SymbolsBySource {
		out = append(out, sbs.Symbols...)
	}

	return out
}

// ensureAlertSymbolsInGroups 校验提醒里的股票都在 watchlist 里，缺的提示补加
func ensureAlertSymbolsInGroups(ctx c.Context, configAlerts []alerts.Alert) bool {
	if len(configAlerts) == 0 {
		return true
	}

	inList := make(map[string]bool)
	for _, group := range ctx.Groups {
		for _, symbol := range groupSymbols(group) {
			if canonical, err := cnsymbol.Canonical(symbol); err == nil {
				inList[canonical] = true
			}
		}
	}

	missing := make([]string, 0)
	for _, alert := range configAlerts {
		canonical, err := cnsymbol.Canonical(alert.Symbol)
		if err != nil {
			continue
		}

		if !inList[canonical] {
			missing = append(missing, canonical)
		}
	}

	if len(missing) > 0 {
		fmt.Printf("以下提醒的股票不在 watchlist 里，拿不到行情，请先 ticker-cn add %s\n", strings.Join(missing, " "))

		return false
	}

	return true
}
