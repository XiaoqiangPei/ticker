package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

//nolint:gochecknoglobals
var addConfigPath string

//nolint:gochecknoglobals
var cnCodeWithSuffixRe = regexp.MustCompile(`^([0-9]{6})\.(SH|SS|SZ|BJ)$`)

//nolint:gochecknoglobals
var cnBareCodeRe = regexp.MustCompile(`^[0-9]{6}$`)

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

// normalizeCnSymbol 把用户输入的 A 股代码规范化为带交易所后缀的形式
func normalizeCnSymbol(input string) (string, error) {
	upper := strings.ToUpper(strings.TrimSpace(input))

	if match := cnCodeWithSuffixRe.FindStringSubmatch(upper); match != nil {
		code, suffix := match[1], match[2]
		switch suffix {
		case "SH", "SS":
			return code + ".SH", nil
		case "SZ":
			return code + ".SZ", nil
		case "BJ":
			return code + ".BJ", nil
		}
	}

	if cnBareCodeRe.MatchString(upper) {
		if _, err := strconv.Atoi(upper); err != nil {
			return "", fmt.Errorf("无法识别的代码: %s", input)
		}

		switch {
		case strings.HasPrefix(upper, "60"), strings.HasPrefix(upper, "68"), strings.HasPrefix(upper, "9"):
			return upper + ".SH", nil
		case strings.HasPrefix(upper, "00"), strings.HasPrefix(upper, "30"), strings.HasPrefix(upper, "20"):
			return upper + ".SZ", nil
		case strings.HasPrefix(upper, "43"), strings.HasPrefix(upper, "83"), strings.HasPrefix(upper, "87"), strings.HasPrefix(upper, "92"):
			return upper + ".BJ", nil
		}

		return "", fmt.Errorf("无法识别的 A 股代码前缀: %s", input)
	}

	return "", fmt.Errorf("add 命令仅支持 A 股代码（如 600198、600198.SH、000001.SZ），收到: %s", input)
}

// resolveConfigPath 找到正在使用的配置文件：--config 优先，其次 ~/.ticker.yaml、./.ticker.yaml
func resolveConfigPath() (string, error) {
	if addConfigPath != "" {
		return addConfigPath, nil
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
	symbol, err := normalizeCnSymbol(args[0])
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	note := strings.Join(args[1:], " ")

	configPath, err := resolveConfigPath()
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
			strings.EqualFold(strings.TrimSuffix(match[1], "."), strings.TrimSuffix(symbol, ".")) {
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

	fmt.Printf("已加入监听: %s\n重启 ticker-cn 后生效（配置在启动时读取一次）\n", display)
}

//nolint:gochecknoinits
func init() {
	addCmd.Flags().StringVar(&addConfigPath, "config", "", "指定配置文件路径（默认 ~/.ticker.yaml）")
	rootCmd.AddCommand(addCmd)
}
