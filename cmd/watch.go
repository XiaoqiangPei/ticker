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
		"同时在终端打印。配置文件修改后自动重新加载。Ctrl+C 退出。",
	Run: runWatch,
}

// watchRuntime 保存 watch 的一整套运行时对象
type watchRuntime struct {
	config  c.Config
	monitor *mon.Monitor
	manager *alerts.Manager
	modTime time.Time
	symbols []string
}

//nolint:gochecknoinits
func init() {
	watchCmd.Flags().StringVar(&watchConfigPath, "config", "", "指定配置文件路径（默认 ~/.ticker.yaml）")
	watchCmd.Flags().IntVarP(&watchInterval, "interval", "i", 0, "刷新间隔秒数（默认取配置 interval，默认 5）")
	rootCmd.AddCommand(watchCmd)
}

// buildWatchRuntime 按当前配置文件构建一套 watch 运行时
func buildWatchRuntime(configPath string) (*watchRuntime, error) {
	dep := cli.GetDependencies()

	config, err := cli.GetConfig(dep, configPath, cli.Options{RefreshInterval: watchInterval})
	if err != nil {
		return nil, err
	}

	ctx, err := cli.GetContext(dep, config)
	if err != nil {
		return nil, err
	}

	if len(ctx.Groups) == 0 {
		return nil, fmt.Errorf("配置里没有 watchlist，先运行 ticker-cn add 600198 添加要监听的股票") //nolint:goerr113
	}

	// 提醒价对应的股票必须在 watchlist（或 lots）里，否则拿不到行情
	if !ensureAlertSymbolsInGroups(ctx, config.Alerts) {
		return nil, fmt.Errorf("提醒中的部分股票不在 watchlist 里") //nolint:goerr113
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
	if err != nil {
		return nil, err
	}

	if err := monitor.SetAssetGroup(ctx.Groups[0], 1); err != nil {
		monitor.Stop()

		return nil, fmt.Errorf("取首次行情失败: %w", err) //nolint:goerr113
	}

	manager := alerts.NewManager(config.Alerts, config.Notify)

	var modTime time.Time
	if config.ConfigPath != "" {
		if fi, statErr := os.Stat(config.ConfigPath); statErr == nil {
			modTime = fi.ModTime()
		}
	}

	var symbols []string
	for _, sbs := range ctx.Groups[0].SymbolsBySource {
		symbols = append(symbols, sbs.Symbols...)
	}

	return &watchRuntime{
		config:  config,
		monitor: monitor,
		manager: manager,
		modTime: modTime,
		symbols: symbols,
	}, nil
}

func runWatch(_ *cobra.Command, _ []string) {
	configPath, err := resolveConfigPath(watchConfigPath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	rt, err := buildWatchRuntime(configPath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	defer rt.monitor.Stop()

	if !rt.manager.HasAlerts() {
		fmt.Println("提示：配置里没有 alerts，watch 只会拉行情不会提醒。用 ticker-cn alert 600198 above 8.5 设置。")
	}

	fmt.Printf("watch 已启动：每 %d 秒刷新一次，监听 %s；配置文件修改会自动重新加载；Ctrl+C 退出\n",
		rt.config.RefreshInterval, strings.Join(rt.symbols, "、"))

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	tk := time.NewTicker(time.Duration(rt.config.RefreshInterval) * time.Second)
	defer tk.Stop()

	for {
		select {
		case <-sigCtx.Done():
			fmt.Println("\nwatch 已退出")

			return
		case <-tk.C:
			// 配置文件有变化：热重载（add / alert / 改设置都无需重启）
			if fi, statErr := os.Stat(configPath); statErr == nil && !fi.ModTime().Equal(rt.modTime) {
				newRT, buildErr := buildWatchRuntime(configPath)
				if buildErr == nil {
					rt.monitor.Stop()
					rt = newRT
					tk.Reset(time.Duration(rt.config.RefreshInterval) * time.Second)
					fmt.Println("[配置] 已重新加载监听列表与提醒")
				}
			}

			checkOnce(rt.monitor, rt.manager)
		}
	}
}

// checkOnce 拉一次行情并检查所有提醒，返回本轮行情条数
func checkOnce(monitor *mon.Monitor, manager *alerts.Manager) int {
	quotes := monitor.GetAssetGroupQuote(true)
	messages := make([]alerts.Message, 0)

	for _, q := range quotes.AssetQuotes {
		messages = append(messages, manager.Process(q)...)
	}

	for _, msg := range messages {
		fmt.Println("[提醒]", msg.Body)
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
