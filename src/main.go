package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed app.ico
var appIconICO []byte

//go:embed favicon.svg
var appFaviconSVG []byte

type Config struct {
	SubscriptionURL string `json:"subscription_url"`
	LoginPassword   string `json:"login_password"`
	Port            int    `json:"port"`
	FallbackProxy   string `json:"fallback_proxy"`
	PreferProxy     bool   `json:"prefer_proxy"`
	AllowLAN        bool   `json:"allow_lan"`
	HideTray        bool   `json:"hide_tray"`
}

func defaultConfig() Config {
	return Config{
		Port:          18080,
		FallbackProxy: "http://127.0.0.1:7897",
		PreferProxy:   false,
		AllowLAN:      false,
		HideTray:      false,
	}
}

type logBuffer struct {
	mu    sync.Mutex
	lines []string
}

func (l *logBuffer) Add(format string, args ...any) {
	line := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	l.mu.Lock()
	l.lines = append(l.lines, line)
	if len(l.lines) > 40 {
		l.lines = l.lines[len(l.lines)-40:]
	}
	l.mu.Unlock()
}

func (l *logBuffer) Snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.lines))
	copy(out, l.lines)
	return out
}

type inflightFetch struct {
	done chan struct{}
	res  *fetchResult
	err  error
}

type relayServer struct {
	exePath     string
	configPath  string
	runningPort int
	fileMu      sync.Mutex
	mu          sync.RWMutex
	cfg         Config
	logs        logBuffer
	fetchMu     sync.Mutex
	inflight    map[string]*inflightFetch
	srvMu       sync.Mutex
	mux         http.Handler
	httpSrv     *http.Server
	runningLAN  bool
	tray        *trayApp
	trimMu      sync.Mutex
	trimTimer   *time.Timer
	quitOnce    sync.Once
}

func loadConfigFile(path string) (Config, error) {
	cfg := defaultConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	if cfg.Port < 1024 || cfg.Port > 65535 {
		cfg.Port = 18080
	}
	return cfg, nil
}

func saveConfigFile(path string, cfg Config) error {
	if cfg.Port < 1024 || cfg.Port > 65535 {
		cfg.Port = 18080
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func isSubscriptionEncrypted(h http.Header) bool {
	for k, vals := range h {
		lk := strings.ToLower(k)
		if lk == "subscription-encryption" || strings.HasSuffix(lk, "-subscription-encryption") {
			for _, v := range vals {
				if strings.EqualFold(strings.TrimSpace(v), "true") {
					return true
				}
			}
		}
	}
	return false
}

func decodeBase64Flexible(body []byte) ([]byte, error) {
	cleaned := make([]byte, 0, len(body))
	for _, b := range body {
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			continue
		}
		cleaned = append(cleaned, b)
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	var lastErr error
	for _, enc := range encodings {
		buf := make([]byte, enc.DecodedLen(len(cleaned)))
		n, err := enc.Decode(buf, cleaned)
		if err == nil {
			return buf[:n], nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func looksLikeHTML(data []byte) bool {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
	if len(trimmed) > 64 {
		trimmed = trimmed[:64]
	}
	low := strings.ToLower(string(trimmed))
	return strings.HasPrefix(low, "<!doctype html") || strings.HasPrefix(low, "<html")
}

func decryptSubscription(body []byte, password string) ([]byte, error) {
	if password == "" {
		return nil, errors.New("订阅已加密，请先填写网站登录密码")
	}
	decoded, err := decodeBase64Flexible(body)
	if err != nil {
		return nil, fmt.Errorf("Base64 解码失败: %w", err)
	}
	if len(decoded) <= aes.BlockSize {
		return nil, errors.New("加密数据过短（不足 16 字节 IV）")
	}
	iv := decoded[:aes.BlockSize]
	ciphertext := decoded[aes.BlockSize:]
	if len(ciphertext)%aes.BlockSize != 0 {
		return nil, errors.New("密文长度不是 16 字节的整数倍")
	}

	key := md5.Sum([]byte(password))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(ciphertext, ciphertext)

	padLen := int(ciphertext[len(ciphertext)-1])
	if padLen == 0 || padLen > aes.BlockSize || padLen > len(ciphertext) {
		return nil, errors.New("AES 解密失败，请检查登录密码是否正确")
	}
	for i := len(ciphertext) - padLen; i < len(ciphertext); i++ {
		if int(ciphertext[i]) != padLen {
			return nil, errors.New("AES 解密失败，请检查登录密码是否正确")
		}
	}
	plain := ciphertext[:len(ciphertext)-padLen]
	if !utf8.Valid(plain) {
		return nil, errors.New("解密结果不是有效的 UTF-8 文本，请检查密码是否正确")
	}
	plain = bytes.TrimPrefix(plain, []byte{0xEF, 0xBB, 0xBF})
	return plain, nil
}

type fetchResult struct {
	body      []byte
	headers   http.Header
	encrypted bool
	elapsed   time.Duration
}

func (s *relayServer) getConfig() Config {
	s.fileMu.Lock()
	diskCfg, err := loadConfigFile(s.configPath)
	s.fileMu.Unlock()
	if err == nil {
		s.mu.Lock()
		s.cfg = diskCfg
		s.mu.Unlock()
		return diskCfg
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *relayServer) setHideTrayPersisted(hide bool) error {
	s.fileMu.Lock()
	cfg, err := loadConfigFile(s.configPath)
	if err != nil {
		s.mu.RLock()
		cfg = s.cfg
		s.mu.RUnlock()
	}
	cfg.HideTray = hide
	err = saveConfigFile(s.configPath, cfg)
	s.fileMu.Unlock()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
	if s.tray != nil {
		s.tray.SetHidden(hide)
	}
	if hide {
		s.logs.Add("已隐藏系统托盘图标并保存到配置")
	} else {
		s.logs.Add("已恢复显示系统托盘图标并保存到配置")
	}
	return nil
}

const maxUpstreamBodyBytes = 20 << 20 // 20 MiB safety cap

func normalizeProxyURL(raw string) (*url.URL, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return nil, nil
	}
	if !strings.Contains(p, "://") {
		p = "http://" + p
	}
	pu, err := url.Parse(p)
	if err != nil || pu.Host == "" {
		return nil, fmt.Errorf("代理地址无效: %s", raw)
	}
	return pu, nil
}

func (s *relayServer) fetchAndDecrypt(ctx context.Context, userAgent string) (*fetchResult, error) {
	if userAgent == "" {
		userAgent = "clash-verge/v2.5.10"
	}

	s.fetchMu.Lock()
	if s.inflight == nil {
		s.inflight = make(map[string]*inflightFetch)
	}
	if call, ok := s.inflight[userAgent]; ok {
		s.fetchMu.Unlock()
		s.logs.Add("检测到并发订阅请求，复用进行中的上游拉取...")
		select {
		case <-call.done:
			return call.res, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &inflightFetch{done: make(chan struct{})}
	s.inflight[userAgent] = call
	s.fetchMu.Unlock()

	go func() {
		fetchCtx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
		defer cancel()
		call.res, call.err = s.doFetchAndDecrypt(fetchCtx, userAgent)
		s.fetchMu.Lock()
		delete(s.inflight, userAgent)
		s.fetchMu.Unlock()
		close(call.done)
	}()

	select {
	case <-call.done:
		return call.res, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *relayServer) hasInflightFetch() bool {
	s.fetchMu.Lock()
	defer s.fetchMu.Unlock()
	return len(s.inflight) > 0
}

func (s *relayServer) performMemoryTrim() {
	runtime.GC()
	debug.FreeOSMemory()
	trimProcessWorkingSet()
}

func (s *relayServer) scheduleMemoryTrim(delay time.Duration) {
	s.trimMu.Lock()
	defer s.trimMu.Unlock()
	if s.trimTimer != nil {
		s.trimTimer.Stop()
	}
	s.trimTimer = time.AfterFunc(delay, func() {
		if s.hasInflightFetch() {
			return
		}
		s.performMemoryTrim()
	})
}

// startMemoryWatchdog trims cold pages (including Go 1.27's 32 MiB FIPS DRBG .bss scratch
// buffer if security/DLP hooks or Windows scanners fault it into resident RAM) while idle.
func (s *relayServer) startMemoryWatchdog() {
	go func() {
		// Multi-stage startup trim covers both immediate launch and delayed DLL hook scans.
		for _, wait := range []time.Duration{2 * time.Second, 6 * time.Second, 12 * time.Second} {
			time.Sleep(wait)
			if !s.hasInflightFetch() {
				s.performMemoryTrim()
			}
		}
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		const trimThresholdBytes = 10 << 20 // 10 MiB total working set
		for range ticker.C {
			if s.hasInflightFetch() {
				continue
			}
			ws := getProcessWorkingSetBytes()
			if ws == 0 || ws > trimThresholdBytes {
				s.performMemoryTrim()
			}
		}
	}()
}

func (s *relayServer) doFetchAndDecrypt(ctx context.Context, userAgent string) (*fetchResult, error) {
	defer s.scheduleMemoryTrim(3 * time.Second)
	start := time.Now()
	cfg := s.getConfig()
	subURL := strings.TrimSpace(cfg.SubscriptionURL)
	if !strings.HasPrefix(subURL, "http://") && !strings.HasPrefix(subURL, "https://") {
		return nil, errors.New("请先在设置页面填写有效的订阅链接（http:// 或 https:// 开头）")
	}

	type attempt struct {
		mode  string
		proxy string
	}
	var attempts []attempt
	fb := strings.TrimSpace(cfg.FallbackProxy)
	if cfg.PreferProxy && fb != "" {
		attempts = append(attempts, attempt{"代理(" + fb + ")", fb}, attempt{"直连", ""})
	} else {
		attempts = append(attempts, attempt{"直连", ""})
		if fb != "" {
			attempts = append(attempts, attempt{"代理(" + fb + ")", fb})
		}
	}

	var resp *http.Response
	var body []byte
	var lastErr error

	for _, att := range attempts {
		s.logs.Add("通过[%s]拉取上游订阅...", att.mode)
		tr := &http.Transport{
			DialContext:       (&net.Dialer{Timeout: 12 * time.Second}).DialContext,
			DisableKeepAlives: true,
			TLSNextProto:      make(map[string]func(authority string, c *tls.Conn) http.RoundTripper),
			ReadBufferSize:    8192,
			WriteBufferSize:   4096,
		}
		if att.proxy != "" {
			pu, err := normalizeProxyURL(att.proxy)
			if err != nil {
				lastErr = err
				s.logs.Add("[%s]跳过: %v", att.mode, lastErr)
				continue
			}
			tr.Proxy = http.ProxyURL(pu)
		}
		client := &http.Client{Transport: tr, Timeout: 30 * time.Second}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, subURL, nil)
		if err != nil {
			tr.CloseIdleConnections()
			return nil, err
		}
		req.Header.Set("User-Agent", userAgent)

		r, err := client.Do(req)
		if err != nil {
			tr.CloseIdleConnections()
			lastErr = err
			s.logs.Add("[%s]失败: %v", att.mode, err)
			continue
		}
		b, readErr := io.ReadAll(io.LimitReader(r.Body, maxUpstreamBodyBytes+1))
		_ = r.Body.Close()
		tr.CloseIdleConnections()
		if readErr != nil {
			lastErr = readErr
			s.logs.Add("[%s]读取失败: %v", att.mode, readErr)
			continue
		}
		if len(b) > maxUpstreamBodyBytes {
			lastErr = errors.New("上游响应体积超过 20 MB 安全限制")
			s.logs.Add("[%s]失败: %v", att.mode, lastErr)
			continue
		}
		if r.StatusCode < 200 || r.StatusCode >= 300 {
			lastErr = fmt.Errorf("HTTP %d", r.StatusCode)
			s.logs.Add("[%s]返回异常状态码: HTTP %d", att.mode, r.StatusCode)
			continue
		}
		resp = r
		body = b
		lastErr = nil
		break
	}

	if lastErr != nil || resp == nil {
		return nil, fmt.Errorf("拉取上游订阅失败: %v", lastErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("上游订阅返回异常状态码: HTTP %d", resp.StatusCode)
	}

	encrypted := isSubscriptionEncrypted(resp.Header)
	out := body
	if encrypted {
		var err error
		out, err = decryptSubscription(body, cfg.LoginPassword)
		if err != nil {
			return nil, err
		}
		if looksLikeHTML(out) {
			return nil, errors.New("解密结果是 HTML 页面而非 Clash 配置，请检查订阅链接或上游状态")
		}
		s.logs.Add("检测到加密订阅，本地 AES-128-CBC 解密成功 (%d 字节, %dms)", len(out), time.Since(start).Milliseconds())
	} else {
		if looksLikeHTML(out) {
			return nil, errors.New("上游返回了 HTML 页面而非 Clash 配置，请检查订阅链接或尝试通过代理拉取")
		}
		s.logs.Add("上游为明文订阅，直接透传 (%d 字节, %dms)", len(out), time.Since(start).Milliseconds())
	}

	return &fetchResult{
		body:      out,
		headers:   resp.Header,
		encrypted: encrypted,
		elapsed:   time.Since(start),
	}, nil
}

func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func isAllowedLocalHost(hostHeader string, port int) bool {
	h, p, err := net.SplitHostPort(strings.TrimSpace(hostHeader))
	if err != nil {
		return false
	}
	if p != strconv.Itoa(port) {
		return false
	}
	lh := strings.ToLower(strings.Trim(h, "[]"))
	return lh == "127.0.0.1" || lh == "localhost" || lh == "::1"
}

func isAllowedLocalOrigin(origin string, port int) bool {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return false
	}
	return isAllowedLocalHost(u.Host, port)
}

func (s *relayServer) localOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if !isLoopbackRequest(r) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("403 Forbidden: 管理页面仅限本机访问，局域网设备请使用 /sub 接口"))
			return
		}
		if !isAllowedLocalHost(r.Host, s.runningPort) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("403 Forbidden: 非法 Host 头"))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("403 Forbidden: 拒绝跨站请求"))
				return
			}
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !isAllowedLocalOrigin(origin, s.runningPort) {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("403 Forbidden: 非法 Origin"))
				return
			}
			ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
			if !strings.HasPrefix(ct, "application/json") {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusUnsupportedMediaType)
				_, _ = w.Write([]byte("415 Unsupported Media Type: 需要 application/json"))
				return
			}
		}
		next(w, r)
	}
}

type lanItem struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Primary bool   `json:"primary,omitempty"`
}

func isPrivateLANv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	// Exclude 198.18.0.0/15 (Clash/Mihomo TUN virtual interface)
	if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
		return false
	}
	if v4[0] == 192 && v4[1] == 168 {
		return true
	}
	if v4[0] == 10 {
		return true
	}
	if v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31 {
		return true
	}
	return false
}

func shouldIgnoreLANInterface(name string) bool {
	lname := strings.ToLower(name)
	ignoredKeywords := []string{
		"clash", "mihomo", "sing-box", "flclash", "wintun", "utun",
		"vethernet", "hyper-v", "default switch", "wsl",
		"vmware", "vmnet", "virtualbox", "vbox", "host-only",
		"docker", "podman", "veth", "br-",
		"loopback", "npcap", "bluetooth", "蓝牙", "teredo", "isatap",
	}
	for _, kw := range ignoredKeywords {
		if strings.Contains(lname, kw) {
			return true
		}
	}
	return false
}

func getPreferredOutboundIPv4() string {
	conn, err := net.DialTimeout("udp4", "223.5.5.5:53", 300*time.Millisecond)
	if err != nil {
		return ""
	}
	defer func() { _ = conn.Close() }()
	localAddr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || localAddr.IP == nil {
		return ""
	}
	v4 := localAddr.IP.To4()
	if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
		return ""
	}
	if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
		return ""
	}
	return v4.String()
}

func collectLANItems(port int, strictFilter bool) []lanItem {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	outboundIP := getPreferredOutboundIPv4()
	var tierOutbound, tierPhysicalLAN, tierVirtualLAN, tierOther []lanItem
	seen := map[string]bool{}

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if strictFilter && shouldIgnoreLANInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		hasMAC := len(iface.HardwareAddr) > 0
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
				continue
			}
			if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
				continue
			}
			ipStr := v4.String()
			u := fmt.Sprintf("http://%s:%d/sub", ipStr, port)
			if seen[u] {
				continue
			}
			seen[u] = true
			item := lanItem{Name: iface.Name, URL: u}
			switch {
			case outboundIP != "" && ipStr == outboundIP:
				item.Primary = true
				tierOutbound = append(tierOutbound, item)
			case isPrivateLANv4(v4) && hasMAC:
				tierPhysicalLAN = append(tierPhysicalLAN, item)
			case isPrivateLANv4(v4):
				tierVirtualLAN = append(tierVirtualLAN, item)
			default:
				tierOther = append(tierOther, item)
			}
		}
	}

	out := make([]lanItem, 0, len(tierOutbound)+len(tierPhysicalLAN)+len(tierVirtualLAN)+len(tierOther))
	out = append(out, tierOutbound...)
	out = append(out, tierPhysicalLAN...)
	out = append(out, tierVirtualLAN...)
	out = append(out, tierOther...)
	if len(out) > 0 && len(tierOutbound) == 0 && len(tierPhysicalLAN) > 0 {
		out[0].Primary = true
	}
	return out
}

func getLANItems(port int) []lanItem {
	items := collectLANItems(port, true)
	if len(items) == 0 {
		// Fallback for unusual VM/bridged environments where the only adapter matches a filter keyword.
		items = collectLANItems(port, false)
	}
	return items
}

func lanURLsFromItems(items []lanItem) []string {
	urls := make([]string, 0, len(items))
	for _, it := range items {
		urls = append(urls, it.URL)
	}
	return urls
}

func (s *relayServer) startListener(allowLAN bool) error {
	bindHost := "127.0.0.1"
	if allowLAN {
		bindHost = "0.0.0.0"
	}
	addr := fmt.Sprintf("%s:%d", bindHost, s.runningPort)

	s.srvMu.Lock()
	oldSrv := s.httpSrv
	s.httpSrv = nil
	s.srvMu.Unlock()

	if oldSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		_ = oldSrv.Shutdown(ctx)
		cancel()
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           s.mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		WriteTimeout:      70 * time.Second,
	}

	s.srvMu.Lock()
	s.httpSrv = srv
	s.runningLAN = allowLAN
	s.srvMu.Unlock()

	if allowLAN {
		s.logs.Add("已开启局域网访问，监听 0.0.0.0:%d（管理页面仍仅限本机访问）", s.runningPort)
	} else {
		s.logs.Add("当前仅限本机访问，监听 127.0.0.1:%d", s.runningPort)
	}

	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

func (s *relayServer) getRunningLAN() bool {
	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	return s.runningLAN
}

func (s *relayServer) setAllowLANPersisted(enable bool, asyncRebind bool) error {
	s.fileMu.Lock()
	cfg, err := loadConfigFile(s.configPath)
	if err != nil {
		s.mu.RLock()
		cfg = s.cfg
		s.mu.RUnlock()
	}
	cfg.AllowLAN = enable
	err = saveConfigFile(s.configPath, cfg)
	s.fileMu.Unlock()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()

	rebind := func() {
		if err := s.startListener(enable); err != nil {
			s.logs.Add("切换监听模式失败: %v，正在回滚配置并恢复原监听", err)
			s.fileMu.Lock()
			rbCfg, rerr := loadConfigFile(s.configPath)
			if rerr != nil {
				s.mu.RLock()
				rbCfg = s.cfg
				s.mu.RUnlock()
			}
			rbCfg.AllowLAN = !enable
			_ = saveConfigFile(s.configPath, rbCfg)
			s.fileMu.Unlock()
			s.mu.Lock()
			s.cfg = rbCfg
			s.mu.Unlock()
			_ = s.startListener(!enable)
		}
		if s.tray != nil {
			s.tray.UpdateTooltip()
		}
	}
	if asyncRebind {
		go func() {
			time.Sleep(120 * time.Millisecond)
			rebind()
		}()
	} else {
		rebind()
	}
	return nil
}

func (s *relayServer) shutdownHTTP() {
	s.srvMu.Lock()
	srv := s.httpSrv
	s.httpSrv = nil
	s.srvMu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func (s *relayServer) handleSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.logs.Add("收到订阅更新请求 (%s): %s %s", r.RemoteAddr, r.Method, r.URL.Path)
	res, err := s.fetchAndDecrypt(r.Context(), r.Header.Get("User-Agent"))
	if err != nil {
		s.logs.Add("处理失败: %v", err)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte("Relay Error: " + err.Error()))
		}
		return
	}

	for _, name := range []string{
		"Subscription-Userinfo",
		"Content-Disposition",
		"Profile-Update-Interval",
		"Profile-Web-Page-Url",
	} {
		if v := res.headers.Get(name); v != "" {
			w.Header().Set(name, v)
		}
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(res.body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(res.body)
	}
}

func (s *relayServer) handleConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	switch r.Method {
	case http.MethodGet:
		cfg := s.getConfig()
		lanItems := getLANItems(s.runningPort)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"config":       cfg,
			"running_port": s.runningPort,
			"running_lan":  s.getRunningLAN(),
			"lan_urls":     lanURLsFromItems(lanItems),
			"lan_items":    lanItems,
			"auto_start":   isAutoStartEnabled(s.exePath),
		})
	case http.MethodPost:
		var next Config
		if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "JSON 格式错误"})
			return
		}
		next.SubscriptionURL = strings.TrimSpace(next.SubscriptionURL)
		next.FallbackProxy = strings.TrimSpace(next.FallbackProxy)
		if next.Port < 1024 || next.Port > 65535 {
			next.Port = 18080
		}
		// Preserve current HideTray and AllowLAN state (controlled by their dedicated endpoints).
		s.fileMu.Lock()
		curCfg, err := loadConfigFile(s.configPath)
		if err == nil {
			next.HideTray = curCfg.HideTray
			next.AllowLAN = curCfg.AllowLAN
		} else {
			s.mu.RLock()
			next.HideTray = s.cfg.HideTray
			next.AllowLAN = s.cfg.AllowLAN
			s.mu.RUnlock()
		}
		err = saveConfigFile(s.configPath, next)
		s.fileMu.Unlock()
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		s.mu.Lock()
		s.cfg = next
		s.mu.Unlock()
		s.logs.Add("配置已保存到 config.json")
		msg := "配置已保存到 config.json，下次更新立即生效。"
		if next.Port != s.runningPort {
			msg = fmt.Sprintf("配置已保存。端口已改为 %d，退出并重新打开程序后生效。", next.Port)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "message": msg})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *relayServer) handleTest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	res, err := s.fetchAndDecrypt(r.Context(), "clash-verge/v2.5.10")
	if err != nil {
		s.logs.Add("手动测试失败: %v", err)
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":         true,
		"bytes":      len(res.body),
		"encrypted":  res.encrypted,
		"elapsed_ms": res.elapsed.Milliseconds(),
		"userinfo":   res.headers.Get("Subscription-Userinfo"),
	})
}

func (s *relayServer) handleAutoStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enable bool `json:"enable"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "参数错误"})
		return
	}
	if err := setAutoStart(s.exePath, req.Enable); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	if req.Enable {
		s.logs.Add("已开启开机自动启动")
	} else {
		s.logs.Add("已关闭开机自动启动")
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

func (s *relayServer) handleLAN(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enable bool `json:"enable"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "参数错误"})
		return
	}
	if err := s.setAllowLANPersisted(req.Enable, true); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	lanItems := getLANItems(s.runningPort)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":        true,
		"lan_urls":  lanURLsFromItems(lanItems),
		"lan_items": lanItems,
	})
}

func (s *relayServer) handleTray(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Hide bool `json:"hide"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "参数错误"})
		return
	}
	if err := s.setHideTrayPersisted(req.Hide); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

func (s *relayServer) handleLogs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"logs": s.logs.Snapshot()})
}

func (s *relayServer) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte(`{"ok":true}`))
	go func() {
		time.Sleep(150 * time.Millisecond)
		if s.tray != nil {
			s.tray.quit()
		} else {
			os.Exit(0)
		}
	}()
}

func restoreRunningTray(port int) {
	tr := &http.Transport{Proxy: nil}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 2 * time.Second}
	resp, err := client.Post(
		fmt.Sprintf("http://127.0.0.1:%d/api/tray", port),
		"application/json",
		strings.NewReader(`{"hide":false}`),
	)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}

func syncShortcutURL(exePath string, port int) {
	shortcutPath := filepath.Join(filepath.Dir(exePath), "打开设置页面.url")
	if _, err := os.Stat(shortcutPath); err != nil {
		return
	}
	want := fmt.Sprintf("[InternetShortcut]\r\nURL=http://127.0.0.1:%d/\r\n", port)
	cur, err := os.ReadFile(shortcutPath)
	if err == nil && strings.TrimSpace(string(cur)) == strings.TrimSpace(want) {
		return
	}
	_ = os.WriteFile(shortcutPath, []byte(want), 0644)
}

func main() {
	runtime.GOMAXPROCS(2)
	debug.SetGCPercent(25)
	debug.SetMemoryLimit(8 << 20)

	autoStartLaunch := flag.Bool("autostart", false, "由开机自启拉起，遵循配置文件中的托盘隐藏状态")
	flag.Parse()

	exePath, err := os.Executable()
	if err != nil {
		exePath = os.Args[0]
	}
	exePath, _ = filepath.Abs(exePath)
	configPath := filepath.Join(filepath.Dir(exePath), "config.json")

	cfg, _ := loadConfigFile(configPath)
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		_ = saveConfigFile(configPath, cfg)
	}

	// Single-instance check: if already running, restore tray icon (when manually launched) and open Web UI.
	_, isFirst := acquireSingleInstanceMutex("Local\\ClashSubRelayMutex")
	if !isFirst {
		if !*autoStartLaunch {
			restoreRunningTray(cfg.Port)
			openURLInBrowser(fmt.Sprintf("http://127.0.0.1:%d/", cfg.Port))
		}
		return
	}

	// Manual double-click launch always shows the tray icon, even if hide_tray was previously saved as true.
	if !*autoStartLaunch && cfg.HideTray {
		cfg.HideTray = false
		_ = saveConfigFile(configPath, cfg)
	}

	srv := &relayServer{
		exePath:     exePath,
		configPath:  configPath,
		runningPort: cfg.Port,
		cfg:         cfg,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", srv.localOnly(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(indexHTML))
	}))
	mux.HandleFunc("/favicon.ico", srv.localOnly(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/x-icon")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(appIconICO)
	}))
	mux.HandleFunc("/favicon.svg", srv.localOnly(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(appFaviconSVG)
	}))
	mux.HandleFunc("/sub", srv.handleSub)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/api/config", srv.localOnly(srv.handleConfig))
	mux.HandleFunc("/api/test", srv.localOnly(srv.handleTest))
	mux.HandleFunc("/api/autostart", srv.localOnly(srv.handleAutoStart))
	mux.HandleFunc("/api/lan", srv.localOnly(srv.handleLAN))
	mux.HandleFunc("/api/tray", srv.localOnly(srv.handleTray))
	mux.HandleFunc("/api/logs", srv.localOnly(srv.handleLogs))
	mux.HandleFunc("/api/quit", srv.localOnly(srv.handleQuit))

	srv.mux = mux
	if err := srv.startListener(cfg.AllowLAN); err != nil {
		showErrorDialog(
			"Clash 订阅解密中转工具 - 启动失败",
			fmt.Sprintf("无法监听本地端口 %d：\n%v\n\n可能该端口已被其他程序占用，请关闭占用程序或在 config.json 中修改 port 后重试。", srv.runningPort, err),
		)
		os.Exit(1)
	}
	syncShortcutURL(exePath, srv.runningPort)

	if !strings.HasPrefix(strings.TrimSpace(cfg.SubscriptionURL), "http") {
		go func() {
			time.Sleep(250 * time.Millisecond)
			openURLInBrowser(fmt.Sprintf("http://127.0.0.1:%d/", srv.runningPort))
		}()
	}

	tray := &trayApp{
		exePath: exePath,
		getPort: func() int { return srv.runningPort },
		getAllowLAN: func() bool {
			return srv.getRunningLAN()
		},
		getPrimaryLAN: func() (string, string) {
			items := getLANItems(srv.runningPort)
			if len(items) == 0 {
				return "", ""
			}
			return items[0].Name, items[0].URL
		},
		onOpenUI: func() {
			openURLInBrowser(fmt.Sprintf("http://127.0.0.1:%d/", srv.runningPort))
		},
		onToggleLAN: func(enable bool) {
			_ = srv.setAllowLANPersisted(enable, false)
		},
		onToggleAutoStart: func(enable bool) {
			if err := setAutoStart(exePath, enable); err != nil {
				srv.logs.Add("托盘切换开机自启失败: %v", err)
				return
			}
			if enable {
				srv.logs.Add("已开启开机自动启动")
			} else {
				srv.logs.Add("已关闭开机自动启动")
			}
		},
		onHideTray: func(hide bool) {
			_ = srv.setHideTrayPersisted(hide)
		},
		onQuit: func() {
			srv.quitOnce.Do(func() {
				srv.shutdownHTTP()
			})
		},
		onAfterMenu: func() {
			srv.scheduleMemoryTrim(3 * time.Second)
		},
	}
	srv.tray = tray
	srv.startMemoryWatchdog()
	tray.runLoop(cfg.HideTray)
}
