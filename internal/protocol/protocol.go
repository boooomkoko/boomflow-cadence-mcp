package protocol

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	Version         = "0.3.2"
	ProtocolVersion = "1"
)

// InstanceInfo describes a running OrCAD Capture or Allegro PCB bridge instance.
type InstanceInfo struct {
	App             string   `json:"app"`
	PID             int      `json:"pid"`
	Port            int      `json:"port"`
	Host            string   `json:"host"`
	InstanceID      string   `json:"instanceId"`
	Token           string   `json:"token"`
	Auth            string   `json:"auth"`
	BridgeVersion   string   `json:"bridgeVersion"`
	ProtocolVersion string   `json:"protocolVersion"`
	CadenceVersion  string   `json:"cadenceVersion"`
	Designs         []string `json:"designs"`
	UpdatedAt       int64    `json:"updatedAt"`
	Alive           bool     `json:"alive,omitempty"`
	LatencyMs       int64    `json:"latencyMs,omitempty"`
	FilePath        string   `json:"-"`
}

// PublicInstance is a redacted view of InstanceInfo safe to return to AI/MCP clients (no token!).
type PublicInstance struct {
	App             string   `json:"app"`
	PID             int      `json:"pid"`
	Port            int      `json:"port"`
	Host            string   `json:"host"`
	InstanceID      string   `json:"instanceId"`
	Auth            string   `json:"auth"`
	BridgeVersion   string   `json:"bridgeVersion"`
	ProtocolVersion string   `json:"protocolVersion"`
	CadenceVersion  string   `json:"cadenceVersion"`
	Designs         []string `json:"designs"`
	Alive           bool     `json:"alive"`
	LatencyMs       int64    `json:"latencyMs"`
}

func (i InstanceInfo) Public() PublicInstance {
	designs := i.Designs
	if designs == nil {
		designs = []string{}
	}
	return PublicInstance{
		App:             i.App,
		PID:             i.PID,
		Port:            i.Port,
		Host:            i.Host,
		InstanceID:      i.InstanceID,
		Auth:            i.Auth,
		BridgeVersion:   i.BridgeVersion,
		ProtocolVersion: i.ProtocolVersion,
		CadenceVersion:  i.CadenceVersion,
		Designs:         designs,
		Alive:           i.Alive,
		LatencyMs:       i.LatencyMs,
	}
}

// HelloMessage is sent by bridge servers immediately upon TCP connection.
type HelloMessage struct {
	Challenge string `json:"challenge"`
	Auth      string `json:"auth"`
	App       string `json:"app"`
	Protocol  string `json:"protocol"`
}

// Response is a single-line JSON reply returned by a bridge server.
type Response struct {
	ID        string          `json:"id"`
	Status    string          `json:"status"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	Message   string          `json:"message,omitempty"`
	DetailB64 string          `json:"detail_b64,omitempty"`
}

func HomeDir() string {
	if env := strings.TrimSpace(os.Getenv("BOOMFLOW_CADENCE_MCP_HOME")); env != "" {
		return env
	}
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		return filepath.Join(local, "boomflow-cadence-mcp")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".boomflow-cadence-mcp")
	}
	return filepath.Join(os.TempDir(), "boomflow-cadence-mcp")
}

func InstancesDir() string {
	return filepath.Join(HomeDir(), "instances")
}

func TmpDir() string {
	return filepath.Join(HomeDir(), "tmp")
}

func BackupsDir() string {
	return filepath.Join(HomeDir(), "backups")
}

func BinDir() string {
	return filepath.Join(HomeDir(), "bin")
}

func BridgesDir() string {
	return filepath.Join(HomeDir(), "bridges")
}

func RandomHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func ComputeHMAC(token, challenge string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(challenge))
	return hex.EncodeToString(mac.Sum(nil))
}

func EncodeB64(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}

func DecodeB64(s string) (string, error) {
	clean := strings.TrimSpace(s)
	if clean == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// WriteInstanceFile atomically writes an InstanceInfo JSON descriptor.
func WriteInstanceFile(info InstanceInfo) (string, error) {
	dir := InstancesDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if info.Host == "" {
		info.Host = "127.0.0.1"
	}
	if info.UpdatedAt == 0 {
		info.UpdatedAt = time.Now().Unix()
	}
	fileName := fmt.Sprintf("%s-%d.json", info.App, info.PID)
	target := filepath.Join(dir, fileName)
	tmp := target + ".tmp"
	data, err := json.Marshal(info)
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return target, nil
}

// ListInstances scans the local instance registry, optionally verifying live TCP ping.
// Dead instances whose registry files cannot be reached are skipped (and pruned if pruneStale is true).
func ListInstances(ctx context.Context, appFilter string, verifyLive bool, pruneStale bool) ([]InstanceInfo, error) {
	dir := InstancesDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []InstanceInfo{}, nil
		}
		return nil, err
	}

	var result []InstanceInfo
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		fullPath := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		var info InstanceInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			continue
		}
		if info.Host == "" {
			info.Host = "127.0.0.1"
		}
		info.FilePath = fullPath
		if appFilter != "" && !strings.EqualFold(info.App, appFilter) {
			continue
		}
		if verifyLive {
			start := time.Now()
			pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			resp, err := Call(pingCtx, info, "ping", nil, 2*time.Second)
			cancel()
			if err != nil || resp.Status != "OK" {
				if pruneStale && time.Now().Unix()-info.UpdatedAt > 10 {
					_ = os.Remove(fullPath)
				}
				continue
			}
			info.Alive = true
			info.LatencyMs = time.Since(start).Milliseconds()
			var pingRes struct {
				Designs        []string `json:"designs"`
				CadenceVersion string   `json:"cadenceVersion"`
				BridgeVersion  string   `json:"bridgeVersion"`
				InstanceID     string   `json:"instanceId"`
			}
			if err := json.Unmarshal(resp.Result, &pingRes); err == nil {
				if pingRes.Designs != nil {
					info.Designs = pingRes.Designs
				}
				if pingRes.CadenceVersion != "" {
					info.CadenceVersion = pingRes.CadenceVersion
				}
				if pingRes.BridgeVersion != "" {
					info.BridgeVersion = pingRes.BridgeVersion
				}
				if pingRes.InstanceID != "" {
					info.InstanceID = pingRes.InstanceID
				}
			}
		}
		result = append(result, info)
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].App != result[j].App {
			return result[i].App < result[j].App
		}
		return result[i].Port < result[j].Port
	})
	return result, nil
}

// ResolveInstance finds a single live bridge instance matching app and optional instanceID.
func ResolveInstance(ctx context.Context, app string, instanceID string) (InstanceInfo, error) {
	instances, err := ListInstances(ctx, app, true, true)
	if err != nil {
		return InstanceInfo{}, err
	}
	if len(instances) == 0 {
		return InstanceInfo{}, fmt.Errorf("no running %s bridge instance found (load the %s bridge script or run 'boomflow-cadence-mcp install')", app, app)
	}
	if strings.TrimSpace(instanceID) == "" {
		return instances[0], nil
	}
	for _, inst := range instances {
		if strings.EqualFold(inst.InstanceID, instanceID) || fmt.Sprintf("%d", inst.Port) == instanceID || fmt.Sprintf("%d", inst.PID) == instanceID {
			return inst, nil
		}
	}
	return InstanceInfo{}, fmt.Errorf("%s bridge instance %q not found among %d active instance(s)", app, instanceID, len(instances))
}

// Call executes a single authenticated request against a Capture or Allegro bridge over loopback TCP.
func Call(ctx context.Context, inst InstanceInfo, command string, params map[string]any, timeout time.Duration) (Response, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	host := inst.Host
	if host == "" {
		host = "127.0.0.1"
	}
	// Safety invariant: refuse non-loopback targets
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return Response{}, fmt.Errorf("refusing non-loopback bridge host: %s", host)
	}

	dialer := &net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", fmt.Sprintf("%s:%d", host, inst.Port))
	if err != nil {
		return Response{}, fmt.Errorf("connect %s:%d failed: %w", host, inst.Port, err)
	}
	defer conn.Close()

	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	reader := bufio.NewReaderSize(conn, 64*1024)
	helloLine, err := reader.ReadBytes('\n')
	if err != nil {
		return Response{}, fmt.Errorf("read challenge failed: %w", err)
	}
	var hello HelloMessage
	if err := json.Unmarshal(helloLine, &hello); err != nil {
		return Response{}, fmt.Errorf("parse challenge failed: %w", err)
	}

	reqID := fmt.Sprintf("mcp-%d", time.Now().UnixNano())
	reqObj := map[string]any{
		"id":      reqID,
		"command": command,
		"timeout": timeout.Milliseconds(),
	}
	if params != nil {
		reqObj["params"] = params
	} else {
		reqObj["params"] = map[string]any{}
	}

	authMode := hello.Auth
	if authMode == "" {
		authMode = inst.Auth
	}
	if authMode == "hmac-sha256" || authMode == "" {
		reqObj["hmac"] = ComputeHMAC(inst.Token, hello.Challenge)
	} else {
		reqObj["token"] = inst.Token
	}

	wire, err := json.Marshal(reqObj)
	if err != nil {
		return Response{}, err
	}
	wire = append(wire, '\n')
	if _, err := conn.Write(wire); err != nil {
		return Response{}, fmt.Errorf("write request failed: %w", err)
	}

	respLine, err := reader.ReadBytes('\n')
	if err != nil {
		return Response{}, fmt.Errorf("read response failed: %w", err)
	}
	var resp Response
	if err := json.Unmarshal(respLine, &resp); err != nil {
		return Response{}, fmt.Errorf("parse response JSON failed: %w (raw=%q)", err, string(respLine))
	}
	return resp, nil
}

// BackupFile creates a timestamped copy of a design file (.DSN / .brd) before modification.
func BackupFile(srcPath string, backupDir string) (string, int64, error) {
	if strings.TrimSpace(srcPath) == "" {
		return "", 0, errors.New("source path is empty")
	}
	info, err := os.Stat(srcPath)
	if err != nil {
		return "", 0, fmt.Errorf("stat source file: %w", err)
	}
	if info.IsDir() {
		return "", 0, fmt.Errorf("source path is a directory: %s", srcPath)
	}
	if strings.TrimSpace(backupDir) == "" {
		backupDir = BackupsDir()
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("create backup directory: %w", err)
	}

	base := filepath.Base(srcPath)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	stamp := time.Now().Format("20060102-150405")
	dstPath := filepath.Join(backupDir, fmt.Sprintf("%s.%s.bak%s", stem, stamp, ext))

	in, err := os.Open(srcPath)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()

	out, err := os.Create(dstPath)
	if err != nil {
		return "", 0, err
	}
	n, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return "", 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return "", 0, closeErr
	}
	return dstPath, n, nil
}
