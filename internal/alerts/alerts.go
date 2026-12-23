// Package alerts checks price quotes against user-defined target levels and
// dispatches notifications (macOS local notification, WeCom group robot
// webhook, ServerChan WeChat push) when a level is crossed.
package alerts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/achannarasappa/ticker/v5/internal/cnsymbol"
	c "github.com/achannarasappa/ticker/v5/internal/common"
)

// Alert and Notify are re-exported aliases of the config types in common
// (kept here for readability at call sites).
type Alert = c.Alert

type Notify = c.Notify

// Message 是一条提醒通知：Title 是推送通道用的短标题（Server酱 上限 32 字符），Body 是完整正文。
type Message struct {
	Title string
	Body  string
}

func (m Message) String() string {
	return m.Body
}

// notificationHTTPTimeout bounds each outbound webhook/send request.
const notificationHTTPTimeout = 8 * time.Second

// serverChanTitleLimit 是 Server酱 推送标题的字符数上限。
const serverChanTitleLimit = 32

// Alert 是配置结构（别名见文件顶部）
// Notify represents configured notification channels — 原定义在 common

// Manager holds alert definitions, per-alert trigger state and the notify channels
type Manager struct {
	alerts  map[string]Alert // key: stateKey
	states  map[string]bool  // key: stateKey -> currently inside trigger zone
	notify  Notify
	client  *http.Client
	macPath string // osascript path, overridable in tests
}

// stateKey builds a stable identity for one alert condition
func stateKey(alert Alert, direction string) string {
	return alert.Symbol + ":" + direction
}

func directions(alert Alert) []string {
	out := make([]string, 0)
	if alert.Above > 0 {
		out = append(out, "above")
	}

	if alert.Below > 0 {
		out = append(out, "below")
	}

	return out
}

// NewManager creates a manager from config. Invalid symbols are skipped.
func NewManager(configAlerts []Alert, notify Notify) *Manager {
	m := &Manager{
		alerts:  make(map[string]Alert),
		states:  make(map[string]bool),
		notify:  notify,
		client:  &http.Client{Timeout: notificationHTTPTimeout},
		macPath: "/usr/bin/osascript",
	}

	for _, alert := range configAlerts {
		canonical, err := cnsymbol.Canonical(alert.Symbol)
		if err != nil {
			continue
		}

		alert.Symbol = canonical

		for _, direction := range directions(alert) {
			m.alerts[stateKey(alert, direction)] = alert
			m.states[stateKey(alert, direction)] = false
		}
	}

	return m
}

// HasAlerts reports whether any valid alert is configured
func (m *Manager) HasAlerts() bool {
	return len(m.alerts) > 0
}

// Process inspects a fresh quote and returns the notification messages for
// newly crossed trigger levels. Called once per quote update.
func (m *Manager) Process(quote c.AssetQuote) []Message {
	if !m.HasAlerts() {
		return nil
	}

	canonical, err := cnsymbol.Canonical(quote.Symbol)
	if err != nil {
		return nil
	}

	messages := make([]Message, 0)

	for _, direction := range []string{"above", "below"} {
		key := canonical + ":" + direction
		alert, exists := m.alerts[key]
		if !exists {
			continue
		}

		price := quote.QuotePrice.Price
		if price <= 0 {
			continue
		}

		inside := (direction == "above" && price >= alert.Above) ||
			(direction == "below" && price <= alert.Below)

		wasInside := m.states[key]
		m.states[key] = inside

		// Fire only on the transition into the trigger zone so the alert re-arms
		// once the price leaves the zone.
		if inside && !wasInside {
			messages = append(messages, buildMessage(alert, quote, price, direction))
		}
	}

	return messages
}

func buildMessage(alert Alert, quote c.AssetQuote, price float64, direction string) Message {
	action := "突破"
	if direction == "below" {
		action = "跌破"
	}

	target := alert.Above
	if direction == "below" {
		target = alert.Below
	}

	title := truncateRunes(fmt.Sprintf("%s ¥%.2f %s%.2f", quote.Name, price, action, target), serverChanTitleLimit)

	body := fmt.Sprintf("%s(%s) 现价 %.2f 元，已%s %.2f", quote.Name, alert.Symbol, price, action, target)
	if alert.Note != "" {
		body += "（" + alert.Note + "）"
	}

	return Message{Title: title, Body: body}
}

// truncateRunes 按字符数截断字符串，超限时以省略号结尾。
func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}

	if limit <= 1 {
		return string(runes[:limit])
	}

	return string(runes[:limit-1]) + "…"
}

// NotifyAll dispatches messages to every configured channel asynchronously and
// returns the messages immediately for synchronous display. Failures are
// returned as error strings via the report channel semantics: they are joined
// into the returned error of each send attempt and printed by the caller of
// Deliver if needed; here failures are silently dropped except server-side.
func (m *Manager) NotifyAll(messages []Message) {
	if len(messages) == 0 {
		return
	}

	go func() {
		for _, message := range messages {
			m.deliver(message)
		}
	}()
}

// deliver sends one message to each configured channel
func (m *Manager) deliver(message Message) {
	macEnabled := m.notify.Mac == nil || *m.notify.Mac

	if macEnabled {
		if err := m.sendMac(message); err != nil {
			fmt.Printf("[alert] mac 通知失败: %v\n", err)
		}
	}

	if m.notify.URL != "" {
		if err := m.sendWebhook(m.notify.URL, message.Body); err != nil {
			fmt.Printf("[alert] webhook 通知失败: %v\n", err)
		}
	}

	if m.notify.Key != "" {
		if err := m.sendServerChan(m.notify.Key, message); err != nil {
			fmt.Printf("[alert] Server酱 通知失败: %v\n", err)
		}
	}
}

// sendMac shows a macOS local notification via AppleScript
func (m *Manager) sendMac(message Message) error {
	script := fmt.Sprintf("display notification %q with title %q sound name \"Glass\"",
		message.Body, message.Title)
	out, err := exec.Command(m.macPath, "-e", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}

	return nil
}

// sendWebhook posts a WeCom group robot text message
func (m *Manager) sendWebhook(url, message string) error {
	payload, err := json.Marshal(map[string]any{
		"msgtype": "text",
		"text":    map[string]string{"content": message},
	})
	if err != nil {
		return err
	}

	resp, err := m.client.Post(url, "application/json", bytes.NewReader(payload)) //nolint:noctx
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status: %d", resp.StatusCode) //nolint:goerr113
	}

	return nil
}

// sendServerChan pushes via ServerChan (sct.ftqq.com) which delivers to WeChat
func (m *Manager) sendServerChan(key string, message Message) error {
	endpoint := "https://sctapi.ftqq.com/" + key + ".send"

	form := url.Values{}
	form.Set("title", truncateRunes(message.Title, serverChanTitleLimit))
	form.Set("desp", message.Body)

	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode())) //nolint:noctx
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status: %d: %s", resp.StatusCode, strings.TrimSpace(string(body))) //nolint:goerr113
	}

	var result struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("invalid Server酱 response: %w", err)
	}

	if result.Code != 0 {
		if result.Message == "" {
			return fmt.Errorf("Server酱 returned code %d", result.Code) //nolint:goerr113
		}

		return fmt.Errorf("Server酱 returned code %d: %s", result.Code, result.Message) //nolint:goerr113
	}

	return nil
}

// FormatAlert renders an alert for list output
func FormatAlert(index int, alert Alert) string {
	parts := make([]string, 0, 3)
	if alert.Above > 0 {
		parts = append(parts, "高于 "+strconv.FormatFloat(alert.Above, 'f', -1, 64))
	}

	if alert.Below > 0 {
		parts = append(parts, "低于 "+strconv.FormatFloat(alert.Below, 'f', -1, 64))
	}

	text := fmt.Sprintf("%d. %s %s", index, alert.Symbol, strings.Join(parts, " 且 "))
	if alert.Note != "" {
		text += "  # " + alert.Note
	}

	return text
}
