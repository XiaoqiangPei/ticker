package cmd

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/achannarasappa/ticker/v5/internal/cnsymbol"
	"github.com/spf13/cobra"
)

//nolint:gochecknoglobals
var alertConfigPath string

//nolint:gochecknoglobals
var alertItemLineRe = regexp.MustCompile(`^\s*-\s*\{`)

// YAML one-line (flow style) entries keep the textual manipulation simple:
//   - {symbol: 600198.SH, above: 8.5, note: 突破前高}

var alertCmd = &cobra.Command{ //nolint:gochecknoglobals
	Use:   "alert <symbol> <above|below> <price> [note]... | alert ls | alert rm <n>",
	Short: "设置目标点位提醒：到价后发通知（配合 watch 命令运行）",
	Long: "设置 A 股目标点位提醒，例如：\n" +
		"  ticker-cn alert 600198 above 8.5 突破前高   （价格涨到 8.50 以上提醒）\n" +
		"  ticker-cn alert 600198 below 6.0 止损       （价格跌到 6.00 以下提醒）\n" +
		"  ticker-cn alert ls                          （查看已设提醒）\n" +
		"  ticker-cn alert rm 2                        （删除第 2 条提醒）\n" +
		"提醒通过 `ticker-cn watch` 后台运行时触发；通知通道在配置文件 notify: 段设置\n" +
		"（mac 本地通知默认开启，webhook 填企业微信群机器人地址，serverchan 填 Server酱 SendKey 发微信）。",
	Args: cobra.MinimumNArgs(1),
	Run:  runAlert,
}

type alertEntryLine struct {
	symbol    string
	direction string
	price     float64
	note      string
	raw       string
}

// directionSet 校验方向参数
//
//nolint:gochecknoglobals
var directionSet = map[string]bool{"above": true, "below": true}

func parseAlertLine(line string) (alertEntryLine, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "- {") {
		return alertEntryLine{}, false
	}

	end := strings.Index(trimmed, "}")
	if end < 0 {
		return alertEntryLine{}, false
	}

	body := trimmed[3:end]
	entry := alertEntryLine{raw: line}

	for _, pair := range strings.Split(body, ",") {
		kv := strings.SplitN(strings.TrimSpace(pair), ":", 2)
		if len(kv) != 2 {
			continue
		}

		key := strings.TrimSpace(kv[0])
		value := strings.Trim(strings.TrimSpace(kv[1]), `"'`)

		switch key {
		case "symbol":
			entry.symbol = value
		case "above":
			entry.price, _ = strconv.ParseFloat(value, 64)
			entry.direction = "above"
		case "below":
			entry.price, _ = strconv.ParseFloat(value, 64)
			entry.direction = "below"
		case "note":
			entry.note = value
		}
	}

	if entry.symbol == "" || (entry.direction != "above" && entry.direction != "below") {
		return alertEntryLine{}, false
	}

	return entry, true
}

// buildAlertEntryLine 渲染一行 alerts 配置
func buildAlertEntryLine(symbol, direction string, price float64, note string) string {
	parts := []string{"symbol: " + symbol, direction + ": " + strconv.FormatFloat(price, 'f', -1, 64)}
	if note != "" {
		parts = append(parts, "note: "+note)
	}

	return "  - {" + strings.Join(parts, ", ") + "}"
}

// loadAlertLines 读取配置文件并按行返回，同时解析出 alerts 块的行号范围
func loadAlertLines(configPath string) ([]string, error) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("读取配置失败: %w", err)
	}

	return strings.Split(string(raw), "\n"), nil
}

func findAlertBlock(lines []string) (start, end int, found bool) {
	for i, line := range lines {
		if strings.TrimSpace(line) == "alerts:" {
			j := i + 1
			for j < len(lines) && (alertItemStart(lines[j]) || strings.TrimSpace(lines[j]) == "") {
				if strings.TrimSpace(lines[j]) == "" {
					break
				}

				j++
			}

			return i, j, true
		}
	}

	return 0, 0, false
}

func alertItemStart(line string) bool {
	trimmed := strings.TrimSpace(line)

	return strings.HasPrefix(trimmed, "- {")
}

func writeLines(configPath string, lines []string) error {
	output := strings.Join(lines, "\n")
	if !strings.HasSuffix(output, "\n") {
		output += "\n"
	}

	return os.WriteFile(configPath, []byte(output), 0o644) //nolint:gosec
}

// runAlertAdd 添加或替换一条提醒
func runAlertAdd(configPath string, args []string) {
	symbol, err := cnsymbol.Canonical(args[0])
	if err != nil {
		fmt.Println("alert", err)
		os.Exit(1)
	}

	if len(args) < 3 {
		fmt.Println("用法: ticker-cn alert <symbol> <above|below> <price> [note]。例如: ticker-cn alert 600198 above 8.5 突破前高")
		os.Exit(1)
	}

	direction := strings.ToLower(args[1])
	if !directionSet[direction] {
		fmt.Printf("方向只支持 above（涨到）或 below（跌到），收到: %s\n", args[1])
		os.Exit(1)
	}

	price, err := strconv.ParseFloat(args[2], 64)
	if err != nil || price <= 0 {
		fmt.Printf("价格无效: %s\n", args[2])
		os.Exit(1)
	}

	note := strings.Join(args[3:], " ")

	lines, err := loadAlertLines(configPath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	newLine := buildAlertEntryLine(symbol, direction, price, note)

	start, end, found := findAlertBlock(lines)
	if found {
		// 同一符号同一方向：替换已有行
		for i := start + 1; i < end; i++ {
			if entry, ok := parseAlertLine(lines[i]); ok &&
				strings.EqualFold(entry.symbol, symbol) && entry.direction == direction {
				lines[i] = newLine

				if err := writeLines(configPath, lines); err != nil {
					fmt.Printf("写入配置失败: %v\n", err)
					os.Exit(1)
				}

				fmt.Printf("已更新提醒: %s\n运行中的 watcher/界面将在数秒内自动加载\n", FormatEntry(symbol, direction, price, note))

				return
			}
		}

		lines = append(lines[:end], append([]string{newLine}, lines[end:]...)...)
	} else {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}

		lines = append(lines, "alerts:", newLine)
	}

	if err := writeLines(configPath, lines); err != nil {
		fmt.Printf("写入配置失败: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("已设置提醒: %s\n运行中的 watcher/界面将在数秒内自动加载\n", FormatEntry(symbol, direction, price, note))
}

// FormatEntry 输出提醒的简要描述
func FormatEntry(symbol, direction string, price float64, note string) string {
	action := "涨到"
	if direction == "below" {
		action = "跌到"
	}

	text := symbol + " " + action + " " + strconv.FormatFloat(price, 'f', -1, 64)
	if note != "" {
		text += "（" + note + "）"
	}

	return text
}

// runAlertList 列出所有提醒
func runAlertList(configPath string) {
	lines, err := loadAlertLines(configPath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	start, end, found := findAlertBlock(lines)
	if !found {
		fmt.Println("还没有设置任何提醒。用法: ticker-cn alert 600198 above 8.5 突破前高")

		return
	}

	index := 0
	for i := start + 1; i < end; i++ {
		entry, ok := parseAlertLine(lines[i])
		if !ok {
			continue
		}

		index++
		fmt.Println(FormatEntry(entry.symbol, entry.direction, entry.price, entry.note))
	}

	if index == 0 {
		fmt.Println("还没有设置任何提醒。用法: ticker-cn alert 600198 above 8.5 突破前高")
	}
}

// runAlertRemove 删除第 n 条提醒（按 ls 显示的序号）
func runAlertRemove(configPath string, arg string) {
	indexToRemove, err := strconv.Atoi(arg)
	if err != nil || indexToRemove < 1 {
		fmt.Printf("序号无效: %s\n", arg)
		os.Exit(1)
	}

	lines, err := loadAlertLines(configPath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	start, end, found := findAlertBlock(lines)
	if !found {
		fmt.Println("还没有设置任何提醒")

		return
	}

	index := 0
	for i := start + 1; i < end; i++ {
		if _, ok := parseAlertLine(lines[i]); !ok {
			continue
		}

		index++

		if index == indexToRemove {
			lines = append(lines[:i], lines[i+1:]...)
			if err := writeLines(configPath, lines); err != nil {
				fmt.Printf("写入配置失败: %v\n", err)
				os.Exit(1)
			}

			fmt.Printf("已删除第 %d 条提醒\n", indexToRemove)

			return
		}
	}

	fmt.Printf("序号超出范围，用 ticker-cn alert ls 查看已有提醒\n")
}

func runAlert(cmd *cobra.Command, args []string) { //nolint:revive
	configPath, err := resolveConfigPath(alertConfigPath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	sub := strings.ToLower(args[0])

	switch sub {
	case "ls", "list":
		runAlertList(configPath)
	case "rm", "remove", "del":
		if len(args) < 2 {
			fmt.Println("用法: ticker-cn alert rm <序号>，序号见 ticker-cn alert ls")
			os.Exit(1)
		}

		runAlertRemove(configPath, args[1])
	default:
		runAlertAdd(configPath, args)
	}
}

//nolint:gochecknoinits
func init() {
	alertCmd.Flags().StringVar(&alertConfigPath, "config", "", "指定配置文件路径（默认 ~/.ticker.yaml）")
	rootCmd.AddCommand(alertCmd)
}
