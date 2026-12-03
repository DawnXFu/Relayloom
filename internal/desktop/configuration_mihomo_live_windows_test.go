package desktop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

const (
	liveMihomoHost = "relayloom-selector.invalid"
	liveMihomoPass = "relayloom-loopback-fixture"
)

func Test0039MihomoLiveSelectorAfterSourceReplacement(t *testing.T) {
	executable := os.Getenv("RELAYLOOM_MIHOMO_TEST_EXE")
	if executable == "" {
		t.Skip("set RELAYLOOM_MIHOMO_TEST_EXE to the trusted local Mihomo executable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	version, err := exec.CommandContext(ctx, executable, "-v").Output()
	if err != nil || !bytes.Contains(version, []byte("Mihomo Meta")) {
		t.Fatal("local Mihomo executable version probe failed")
	}
	t.Log(strings.SplitN(string(version), "\n", 2)[0])

	oldPort := serveMihomoLiveFixture(t, "old-airport")
	newAPort := serveMihomoLiveFixture(t, "new-airport-a")
	newBPort := serveMihomoLiveFixture(t, "new-airport-b")
	var upstream *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/config", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "proxy-providers:\n  old-airport:\n    type: http\n    url: %s/old\nproxy-groups:\n  - name: Switch\n    type: select\n    use: [old-airport]\nrule-providers:\n  fixture-domain:\n    type: http\n    behavior: domain\n    format: yaml\n    url: %s/rule\nrules:\n  - DOMAIN,%s,Switch\n  - RULE-SET,fixture-domain,REJECT\n  - MATCH,REJECT\n", upstream.URL, upstream.URL, liveMihomoHost)
	})
	mux.HandleFunc("/old", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "proxies:")
		fmt.Fprint(w, mihomoLiveFixtureNode("Old", oldPort))
	})
	mux.HandleFunc("/new", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "proxies:")
		fmt.Fprint(w, mihomoLiveFixtureNode("New A", newAPort), mihomoLiveFixtureNode("New B", newBPort))
	})
	mux.HandleFunc("/rule", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "payload:\n  - example.invalid")
	})
	upstream = httptest.NewServer(mux)
	defer upstream.Close()

	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	service := NewConfigService(host)
	defer service.ServiceShutdown()
	imported := requireGenerationResult(t, service.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "Real selector fixture", URL: upstream.URL + "/config",
	}))
	cfg := &imported.Configuration
	if len(cfg.Groups) != 1 || len(cfg.Targets) != 1 || cfg.Targets[0].Format != "mihomo" {
		t.Fatal("complete import did not assemble the fixture group and Mihomo target")
	}
	groupID, mihomoTargetID := cfg.Groups[0].ID, cfg.Targets[0].ID
	cfg = requireGenerationResult(t, service.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-targets",
		Targets: []resources.Target{cfg.Targets[0], {Format: "singbox"}, {Format: "uri_base64"}},
	}))
	initialRouting := cfg.Routing
	service.generatePending(ctx)
	delivery := GroupRequest{ID: mihomoTargetID}
	address := getLiveLoopbackPort(t)
	settings := requireGenerationResult(t, host.GetSettings(ctx))
	requireGenerationResult(t, host.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: settings.RefreshMinutes, SubscriptionPort: &address, ExpectedRevision: settings.Revision,
	}))
	requireGenerationResult(t, service.RebindSubscriptionServer(ctx))
	requireGenerationResult(t, service.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: mihomoTargetID, Enabled: true}))
	localURL := *requireGenerationResult(t, service.GetSubscriptionURL(ctx, delivery))
	before := getMihomoLiveSubscription(t, ctx, localURL)
	if !bytes.Contains(before, []byte(fmt.Sprint(oldPort))) ||
		!bytes.Contains(before, []byte("DOMAIN,"+liveMihomoHost+","+generation.StableTag("group", groupID))) {
		t.Fatal("initial delivery differs from the imported source and route")
	}

	nextSource := requireGenerationResult(t, service.ImportNodeLinks(ctx, ConfigurationResourceImport{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Name: "Replacement airport", URL: upstream.URL + "/new",
	}))
	group := resources.Ref{Kind: "group", ID: groupID}
	cfg = requireGenerationResult(t, service.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: nextSource.Revision, Kind: "take-over", Resource: group, Confirmed: true,
	}))
	replacement := resources.Ref{Kind: "source", ID: nextSource.ID}
	cfg = requireGenerationResult(t, service.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-members", Resource: group, Members: []resources.Ref{replacement},
	}))
	cfg = requireGenerationResult(t, service.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-scope", Scope: []resources.Ref{replacement},
	}))
	if cfg.Groups[0].ID != groupID || !reflect.DeepEqual(cfg.Routing, initialRouting) {
		t.Fatal("source replacement changed group identity or routing")
	}
	service.generatePending(ctx)
	if *requireGenerationResult(t, service.GetSubscriptionURL(ctx, delivery)) != localURL {
		t.Fatal("source replacement changed the Mihomo delivery URL")
	}
	delivered := getMihomoLiveSubscription(t, ctx, localURL)
	if bytes.Equal(delivered, before) ||
		!bytes.Contains(delivered, []byte("DOMAIN,"+liveMihomoHost+","+generation.StableTag("group", groupID))) {
		t.Fatal("replacement did not update delivery while retaining its rule")
	}
	for _, target := range cfg.Targets {
		view := requireGenerationResult(t, service.GetArtifactStatus(ctx, GroupRequest{ID: target.ID}))
		if (target.Format == "singbox") == (view.Digest != "") {
			t.Fatalf("format %s isolation failed, digest present=%t", target.Format, view.Digest != "")
		}
	}

	tree := requireGenerationResult(t, service.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	sourceIndex := slices.IndexFunc(tree.Sources, func(owner ConfigurationTreeSource) bool { return owner.ID == nextSource.ID })
	if sourceIndex < 0 || len(tree.Sources[sourceIndex].Nodes) != 2 {
		t.Fatal("replacement source did not contribute exactly two runtime candidates")
	}
	nodes := tree.Sources[sourceIndex].Nodes
	first := generation.StableTag("node", nodes[0].ID)
	second := generation.StableTag("node", nodes[1].ID)
	selector := generation.StableTag("group", groupID)
	mihomoExerciseSelector(t, ctx, executable, delivered, selector, first, second)
	t.Log("same subscription address and routing group, runtime marker new-airport-a -> new-airport-b; sing-box incompatible, Mihomo and URI delivery generated")
}

func mihomoLiveFixtureNode(name string, port int) string {
	return fmt.Sprintf("  - {name: %s, type: ss, server: 127.0.0.1, port: %d, cipher: aes-128-gcm, password: %s}\n", name, port, liveMihomoPass)
}

func getMihomoLiveSubscription(t *testing.T, ctx context.Context, address string) []byte {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		t.Fatal("invalid subscription request")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal("local subscription request failed")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || len(body) == 0 {
		t.Fatal("local Mihomo delivery unavailable")
	}
	return body
}

func getLiveLoopbackPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func mihomoExerciseSelector(t *testing.T, ctx context.Context, executable string, delivered []byte, selector, first, second string) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	directory := t.TempDir()
	proxyPort, controllerPort := getLiveLoopbackPort(t), getLiveLoopbackPort(t)
	for controllerPort == proxyPort {
		controllerPort = getLiveLoopbackPort(t)
	}
	var profile map[string]any
	if err := yaml.Unmarshal(delivered, &profile); err != nil {
		t.Fatal(err)
	}
	secret := "relayloom-live-selector-test"
	controller := fmt.Sprintf("127.0.0.1:%d", controllerPort)
	// The profile comes from the actual workbench URL. Only the local listener
	// and test controller are overridden to isolate this client instance.
	profile["mixed-port"], profile["external-controller"], profile["secret"] = proxyPort, controller, secret
	raw, err := yaml.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "config.yaml")
	if err := os.WriteFile(configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	logFile, err := os.Create(filepath.Join(directory, "mihomo.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	client := exec.CommandContext(ctx, executable, "-d", directory, "-f", configPath)
	client.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	client.Stdout, client.Stderr = logFile, logFile
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = client.Wait() }()
	api := "http://" + controller + "/proxies/" + url.PathEscape(selector)
	controllerClient := &http.Client{Timeout: 750 * time.Millisecond}
	call := func(method string, payload []byte) (*http.Response, error) {
		request, err := http.NewRequestWithContext(ctx, method, api, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		request.Header.Set("Authorization", "Bearer "+secret)
		if payload != nil {
			request.Header.Set("Content-Type", "application/json")
		}
		return controllerClient.Do(request)
	}
	readSelection := func() (string, []string, bool) {
		response, err := call(http.MethodGet, nil)
		if err != nil {
			return "", nil, false
		}
		defer response.Body.Close()
		var state struct {
			Now string   `json:"now"`
			All []string `json:"all"`
		}
		err = json.NewDecoder(response.Body).Decode(&state)
		return state.Now, state.All, err == nil && response.StatusCode == http.StatusOK
	}
	readyDeadline := time.Now().Add(12 * time.Second)
	for {
		_, members, ready := readSelection()
		if ready {
			if !slices.Equal(members, []string{first, second}) {
				t.Fatal("running Mihomo selector membership differs from replacement source")
			}
			break
		}
		if ctx.Err() != nil || time.Now().After(readyDeadline) {
			diagnostic, _ := os.ReadFile(logFile.Name())
			t.Fatalf("Mihomo selector controller unavailable: %s", diagnostic)
		}
		time.Sleep(50 * time.Millisecond)
	}
	proxy := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", proxyPort)}
	proxyClient := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 5 * time.Second}
	for _, selection := range []struct{ tag, marker string }{{first, "new-airport-a"}, {second, "new-airport-b"}} {
		body, _ := json.Marshal(map[string]string{"name": selection.tag})
		response, err := call(http.MethodPut, body)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		now, _, ok := readSelection()
		if !ok || response.StatusCode != http.StatusNoContent || now != selection.tag {
			t.Fatalf("Mihomo failed to activate selector candidate %s", selection.tag)
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+liveMihomoHost+"/proof", nil)
		if err != nil {
			t.Fatal(err)
		}
		throughProxy, err := proxyClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		marker, readErr := io.ReadAll(throughProxy.Body)
		throughProxy.Body.Close()
		if readErr != nil || throughProxy.StatusCode != http.StatusOK || string(marker) != selection.marker {
			t.Fatalf("runtime route did not reach selector candidate %s: status %d", selection.tag, throughProxy.StatusCode)
		}
	}
}

func serveMihomoLiveFixture(t *testing.T, marker string) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				_ = serveMihomoLiveConnection(conn, marker)
			}()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func mihomoFixtureAEAD(salt []byte) (cipher.AEAD, error) {
	master := md5.Sum([]byte(liveMihomoPass))
	key, err := hkdf.Key(sha1.New, master[:], salt, "ss-subkey", 16)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func serveMihomoLiveConnection(conn net.Conn, marker string) error {
	salt := make([]byte, 16)
	if _, err := io.ReadFull(conn, salt); err != nil {
		return err
	}
	aead, err := mihomoFixtureAEAD(salt)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	open := func(size int) ([]byte, error) {
		chunk := make([]byte, size+aead.Overhead())
		if _, err := io.ReadFull(conn, chunk); err != nil {
			return nil, err
		}
		data, err := aead.Open(nil, nonce, chunk, nil)
		for i := range nonce {
			nonce[i]++
			if nonce[i] != 0 {
				break
			}
		}
		return data, err
	}
	var request []byte
	for !bytes.Contains(request, []byte("\r\n\r\n")) {
		length, err := open(2)
		if err != nil {
			return err
		}
		size := int(binary.BigEndian.Uint16(length))
		if size == 0 || size > 0x3fff || len(request)+size > 0x8000 {
			return fmt.Errorf("invalid fixture packet length")
		}
		packet, err := open(size)
		if err != nil {
			return err
		}
		request = append(request, packet...)
	}
	destination := append([]byte{3, byte(len(liveMihomoHost))}, []byte(liveMihomoHost)...)
	destination = append(destination, 0, 80)
	if !bytes.HasPrefix(request, destination) || !bytes.Contains(request[len(destination):], []byte("GET /proof HTTP/1.1\r\n")) {
		return fmt.Errorf("unexpected fixture destination")
	}
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	aead, err = mihomoFixtureAEAD(salt)
	if err != nil {
		return err
	}
	response := []byte(fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(marker), marker))
	length := binary.BigEndian.AppendUint16(nil, uint16(len(response)))
	clear(nonce)
	wire := aead.Seal(salt, nonce, length, nil)
	nonce[0]++
	wire = aead.Seal(wire, nonce, response, nil)
	_, err = conn.Write(wire)
	return err
}
