package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/achannarasappa/ticker/v5/internal/cnsymbol"
	"github.com/spf13/cobra"
)

//nolint:gochecknoglobals
var addConfigPath string

//nolint:gochecknoglobals
var watchlistEntryRe = regexp.MustCompile(`^\s*-\s+([A-Za-z0-9.]+)`)

//nolint:gochecknoglobals
var addCmd = &cobra.Command{
	Use:   "add <symbol> [note]...",
	Short: "把股票加入监听列表（写入配置文件的 watchlist）",
	Long: "把股票加入 ~/.ticker.yaml 的 watchlist，下次启动 ticker-cn 生效。\n" +
		"A股代码支持 600198.SH / 000001.SZ / 430047.BJ 或裸代码 600198（自动判断沪/深/北）。\n" +
		"代码后面的文字会作为注释写入，例如：ticker-cn add 600519 贵州茅台",
	Args: cobra.MinimumNArgs(1),
	Run:  runAdd,
}

// resolveConfigPath 找到正在使用的配置文件：--config 优先，其次 ~/.ticker.yaml、./.ticker.yaml
func resolveConfigPath(flagPath string) (string, error) {
	if flagPath != "" {
		return flagPath, nil
	}

	home, err := os.UserHomeDir()
	if err == nil {
		candidate := filepath.Join(home, ".ticker.yaml")
		if fileExists(candidate) {
			return candidate, nil
		}
	}

	if fileExists(".ticker.yaml") {
		return ".ticker.yaml", nil
	}

	if home != "" {
		return filepath.Join(home, ".ticker.yaml"), nil
	}

	return "", fmt.Errorf("未找到配置文件，可先创建 ~/.ticker.yaml 或用 --config 指定")
}

func fileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func runAdd(_ *cobra.Command, args []string) {
	symbol, err := cnsymbol.Canonical(args[0])
	if err != nil {
		fmt.Println("add", err)
		os.Exit(1)
	}

	note := strings.Join(args[1:], " ")

	configPath, err := resolveConfigPath(addConfigPath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	raw, err := os.ReadFile(configPath)
	if err != nil {
		fmt.Printf("读取配置失败: %v\n", err)
		os.Exit(1)
	}

	lines := strings.Split(string(raw), "\n")

	// 已在列表中则不重复添加
	for _, line := range lines {
		if match := watchlistEntryRe.FindStringSubmatch(line); match != nil &&
			strings.EqualFold(match[1], symbol) {
			fmt.Printf("%s 已在监听列表中，无需重复添加\n", symbol)

			return
		}
	}

	entry := "  - " + symbol
	if note != "" {
		entry += "  # " + note
	}

	inserted := false

	// 找到 watchlist: 块，把新代码插到该项列表的末尾
	for i, line := range lines {
		if strings.TrimSpace(line) != "watchlist:" {
			continue
		}

		j := i + 1
		for j < len(lines) && (watchlistEntryRe.MatchString(lines[j]) || strings.TrimSpace(lines[j]) == "") {
			if strings.TrimSpace(lines[j]) == "" {
				break
			}

			j++
		}

		lines = append(lines[:j], append([]string{entry}, lines[j:]...)...)
		inserted = true

		break
	}

	// 没有 watchlist 块就在文件末尾追加一个
	if !inserted {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}

		lines = append(lines, "watchlist:", entry)
	}

	output := strings.Join(lines, "\n")
	if !strings.HasSuffix(output, "\n") {
		output += "\n"
	}

	if err := os.WriteFile(configPath, []byte(output), 0o644); err != nil { //nolint:gosec,mnd
		fmt.Printf("写入配置失败: %v\n", err)
		os.Exit(1)
	}

	display := symbol
	if note != "" {
		display = symbol + "（" + note + "）"
	}

	fmt.Printf("已加入监听: %s\n正在运行的 ticker-cn 界面或 watch 将在数秒内自动加载\n", display)
}

//nolint:gochecknoinits
func init() {
	addCmd.Flags().StringVar(&addConfigPath, "config", "", "指定配置文件路径（默认 ~/.ticker.yaml）")
	rootCmd.AddCommand(addCmd)
}
