// Package c4authclient 封装 c4auth gRPC 客户端（HasPerms 与 GetUserInfo 两个接口），
// 提供 TLS 连接管理、单次 RPC 超时与统一的 pkg/error 错误映射，供各服务复用。
package c4authclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	auth "github.com/c4forge/server-c4auth/proto/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
)

// DefaultRPCTimeout 单次 gRPC 调用的默认超时时间。
const DefaultRPCTimeout = 3 * time.Second

const (
	msgAuthFailed   = "认证失败"
	msgUserNotFound = "用户不存在"
	maskReplacement = "***"
)

// HasPermsClient 仅包含权限查询方法的窄接口，供权限检测等只需 HasPerms 的调用方依赖。
type HasPermsClient interface {
	HasPerms(ctx context.Context, secretKey string, perms []string) (hasPerms bool, reason string, err error)
}

// Option 配置 Client 的可选参数。
type Option func(*Client)

// WithRPCTimeout 设置单次 RPC 超时时间（须为正数，否则保持默认值）。
func WithRPCTimeout(timeout time.Duration) Option {
	return func(c *Client) {
		if timeout > 0 {
			c.timeout = timeout
		}
	}
}

// Client c4auth gRPC 客户端封装。
// 通过 New 创建的实例拥有内部连接并随 Close 关闭；通过 NewWithClient 创建的实例不关闭外部客户端。
type Client struct {
	authClient auth.AuthClient
	conn       *grpc.ClientConn
	ownsConn   bool
	timeout    time.Duration
}

// New 使用目标地址与 CA 证书文件创建 TLS gRPC 客户端，连接生命周期由该实例管理。
func New(addr, caFile string, opts ...Option) (*Client, error) {
	if strings.TrimSpace(addr) == "" {
		return nil, errors.New("c4auth 服务地址不能为空")
	}
	if strings.TrimSpace(caFile) == "" {
		return nil, errors.New("c4auth CA 证书路径不能为空")
	}
	creds, err := credentials.NewClientTLSFromFile(caFile, "")
	if err != nil {
		return nil, fmt.Errorf("加载 c4auth CA 证书失败: %w", err)
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(creds))
	if err != nil {
		return nil, fmt.Errorf("创建 c4auth gRPC 连接失败: %w", err)
	}

	c := &Client{
		authClient: auth.NewAuthClient(conn),
		conn:       conn,
		ownsConn:   true,
		timeout:    DefaultRPCTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c, nil
}

// NewWithClient 使用外部提供的 auth.AuthClient（或已有连接构造的客户端）创建封装实例。
// Close 不会关闭外部注入的客户端或连接。
func NewWithClient(c auth.AuthClient, opts ...Option) *Client {
	client := &Client{
		authClient: c,
		ownsConn:   false,
		timeout:    DefaultRPCTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(client)
		}
	}
	return client
}

// Close 关闭由本实例创建的底层 gRPC 连接；外部注入的实例调用 Close 不执行任何操作。
func (c *Client) Close() error {
	if c == nil || !c.ownsConn || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// HasPerms 查询指定 secret_key 是否具备全部给定权限。
// 成功返回 (hasPerms, reason, nil)；调用失败返回统一封装后的 *pkg/error.Error。
func (c *Client) HasPerms(ctx context.Context, secretKey string, perms []string) (bool, string, error) {
	if c == nil || c.authClient == nil {
		return false, "", errorpkg.NewDependencyError("c4auth gRPC 客户端未初始化")
	}

	rpcCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	reply, err := c.authClient.HasPerms(rpcCtx, &auth.HasPermsReq{
		SecretKey: secretKey,
		Perms:     perms,
	})
	if err != nil {
		return false, "", mapRPCError(err, secretKey)
	}
	return reply.GetHasPerms(), reply.GetReason(), nil
}

// GetUserInfo 按用户 ID 查询 c4auth 用户信息，返回原始 proto UserInfo。
func (c *Client) GetUserInfo(ctx context.Context, userID int64) (*auth.UserInfo, error) {
	if c == nil || c.authClient == nil {
		return nil, errorpkg.NewDependencyError("c4auth gRPC 客户端未初始化")
	}

	rpcCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	reply, err := c.authClient.GetUserInfo(rpcCtx, &auth.GetUserInfoReq{UserId: userID})
	if err != nil {
		return nil, mapRPCError(err, "")
	}
	return reply, nil
}

func mapRPCError(err error, secretKey string) error {
	cause := maskSecret(err.Error(), secretKey)

	switch status.Code(err) {
	case codes.Unauthenticated:
		return errorpkg.NewUnauthorizedError(msgAuthFailed, cause)
	case codes.NotFound:
		return errorpkg.NewNotFoundError(msgUserNotFound, cause)
	case codes.DeadlineExceeded:
		return errorpkg.NewDependencyTimeoutError(cause)
	default:
		if isTimeoutErr(err) {
			return errorpkg.NewDependencyTimeoutError(cause)
		}
		return errorpkg.NewDependencyError(cause)
	}
}

func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func maskSecret(text, secretKey string) string {
	if secretKey == "" {
		return text
	}
	return strings.ReplaceAll(text, secretKey, maskReplacement)
}
