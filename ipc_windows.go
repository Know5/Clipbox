package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const maxIPCBytes = 64 * 1024

type ipcRequest struct {
	Token  string            `json:"token"`
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args,omitempty"`
}

type ipcResponse struct {
	Value json.RawMessage `json:"value,omitempty"`
	Error string          `json:"error,omitempty"`
}

type ipcClient struct {
	path  string
	token string
}

// The pipe's ACL is restricted to this Windows user. No TCP listener, port
// discovery file or clipboard/API credential is exposed to a browser.
func userPipe(dataDir string) (path, descriptor string, err error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", "", err
	}
	sid := user.User.Sid.String()
	hash := sha256.Sum256([]byte(sid + "|" + strings.ToLower(dataDir)))
	return `\\.\pipe\clipbox-` + hex.EncodeToString(hash[:12]), "D:P(A;;GA;;;" + sid + ")", nil
}

func (c *ipcClient) request(ctx context.Context, method string, args ...any) (json.RawMessage, error) {
	request := ipcRequest{Token: c.token, Method: method}
	for _, arg := range args {
		data, err := json.Marshal(arg)
		if err != nil {
			return nil, err
		}
		request.Args = append(request.Args, data)
	}
	conn, err := winio.DialPipeContext(ctx, c.path)
	if err != nil {
		return nil, fmt.Errorf("无法连接 ClipBox 后台，请重新启动")
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return nil, err
	}
	var result ipcResponse
	if err := json.NewDecoder(io.LimitReader(conn, maxIPCBytes)).Decode(&result); err != nil {
		return nil, fmt.Errorf("ClipBox 后台响应中断，请重试")
	}
	if result.Error != "" {
		return nil, fmt.Errorf("%s", result.Error)
	}
	return result.Value, nil
}

func sameToken(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
