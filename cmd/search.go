package cmd

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/achannarasappa/ticker/v5/internal/cnsymbol"
	"github.com/spf13/cobra"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// 搜索接口与行情同源（腾讯 smartbox），免登录；返回 GBK 编码、Unicode 转义的文本。
const searchURL = "https://smartbox.gtimg.cn/s3/?v=2&t=all&q="

//nolint:gochecknoglobals
var searchClient = &http.Client{Timeout: 8 * time.Second}

//nolint:gochecknoglobals
var searchCmd = &cobra.Command{
	Use:   "search <名称或拼音>",
	Short: "按名称、拼音缩写或代码搜索 A 股，得到可加入监听的代码",
	Long: "按名称、名称拼音缩写或数字代码搜索 A 股，例如：\n" +
		"  ticker-cn search 大唐      （按名称关键字）\n" +
		"  ticker-cn search dtdx      （按拼音缩写）\n" +
		"  ticker-cn search 600198    （按代码）\n" +
		"得到代码后可用 ticker-cn add <代码> 加入监听。",
	Args: cobra.ExactArgs(1),
	Run:  runSearch,
}

// searchEntry 表示一条搜索结果
type searchEntry struct {
	market string // sh / sz / bj / hk 等
	code   string
	name   string
}

// runSearch 执行搜索并打印 A 股结果
func runSearch(_ *cobra.Command, args []string) {
	query := strings.TrimSpace(args[0])
	if query == "" {
		fmt.Println("请输入要搜索的名称或代码")
		os.Exit(1)
	}

	entries, err := searchCn(query)
	if err != nil {
		fmt.Printf("搜索失败: %v\n", err)
		os.Exit(1)
	}

	if len(entries) == 0 {
		fmt.Printf("没有找到与「%s」匹配的 A 股\n", query)

		return
	}

	for _, e := range entries {
		code, err := cnsymbol.Canonical(e.code + "." + strings.ToUpper(e.market))
		if err != nil {
			continue
		}

		fmt.Printf("%s  %s\n", code, e.name)
	}
}

// searchCn 调用腾讯联想接口并解析结果，只返回 A 股（sh/sz/bj）
func searchCn(query string) ([]searchEntry, error) {
	resp, err := searchClient.Get(searchURL + urlEscapeQuery(query)) //nolint:noctx
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status: %d", resp.StatusCode) //nolint:goerr113
	}

	buf := new(strings.Builder)
	if _, err := decodeBody(resp, buf); err != nil {
		return nil, err
	}

	body := buf.String()
	start := strings.Index(body, "\"")
	last := strings.LastIndex(body, "\"")
	if start < 0 || last <= start {
		return []searchEntry{}, nil
	}

	// 接口返回形如 v_hint="sh~600198~\u5927\u5510...\u4fe1~dtdx~GP-A^sz~..."
	payload := body[start+1 : last]
	payload = unescapeUnicode(payload)
	payload = strings.TrimPrefix(payload, "v_hint=")

	entries := make([]searchEntry, 0)
	for _, block := range strings.Split(payload, "^") {
		fields := strings.Split(block, "~")
		if len(fields) < 3 {
			continue
		}

		market := strings.ToLower(strings.TrimSpace(fields[0]))
		if market != "sh" && market != "sz" && market != "bj" {
			continue // 过滤基金、债券与港美股
		}

		entries = append(entries, searchEntry{market: market, code: fields[1], name: unescapeUnicode(fields[2])})
	}

	return entries, nil
}

func urlEscapeQuery(q string) string {
	var b strings.Builder
	for _, r := range q {
		if r > 127 {
			for _, by := range []byte(string(r)) {
				b.WriteString(fmt.Sprintf("%%%02X", by))
			}
		} else {
			b.WriteRune(r)
		}
	}

	return b.String()
}

// unescapeUnicode 把 \uXXXX 序列转换为字符，并按 GBK 解码原始字节
func unescapeUnicode(s string) string {
	if idx := strings.Index(s, "\\u"); idx >= 0 {
		// 形如 \u5927\u5510\u7535\u4fe1 的转义
		var out strings.Builder
		i := 0
		for i < len(s) {
			if i+5 < len(s) && s[i] == '\\' && s[i+1] == 'u' {
				if code, err := strconv.ParseUint(s[i+2:i+6], 16, 32); err == nil {
					out.WriteRune(rune(code))
					i += 6

					continue
				}
			}
			out.WriteByte(s[i])
			i++
		}

		return out.String()
	}

	return s
}

// decodeBody 将 GBK 响应体写入 buf
func decodeBody(resp *http.Response, buf *strings.Builder) (int, error) {
	raw := make([]byte, 0, 4096)
	tmp := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(tmp)
		if n > 0 {
			raw = append(raw, tmp[:n]...)
		}

		if err != nil {
			break
		}
	}

	decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(raw)
	if err != nil {
		return 0, err
	}

	return buf.Write(decoded)
}

//nolint:gochecknoinits
func init() {
	rootCmd.AddCommand(searchCmd)
}
