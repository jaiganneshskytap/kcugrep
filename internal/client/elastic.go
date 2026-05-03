// Package client provides Elasticsearch connection management for kcugrep.
package client

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"golang.org/x/term"
)

// Environments maps environment names to their Elasticsearch URLs.
var Environments = map[string]string{
	"prod":  "https://kibana.prod.skytap.com/elasticsearch",
	"test":  "https://kibana.test.skytap.com/elasticsearch",
	"integ": "https://kibana.integ.skytap.com/elasticsearch",
}

// Config holds the connection configuration for the ES client.
type Config struct {
	Address       string
	User          string
	Password      string
	TLSSkipVerify bool
	Debug         bool
}

// ClusterInfo holds basic info about the connected ES cluster.
type ClusterInfo struct {
	Version     string
	ClusterName string
}

// NewClient creates an Elasticsearch client with the given configuration.
// If authentication fails with 401, it will prompt for credentials interactively.
func NewClient(ctx context.Context, cfg Config) (*elasticsearch.Client, *ClusterInfo, error) {
	// First attempt: try without auth (or with provided auth)
	client, err := createClient(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("creating client: %w", err)
	}

	// Test connection
	info, err := getClusterInfo(ctx, client)
	if err != nil {
		// Check if it's a connection error vs auth error
		if isAuthError(err) {
			return handleAuth(ctx, cfg)
		}
		if isConnectionError(err) {
			return nil, nil, fmt.Errorf("cannot connect to %s — are you on VPN?", cfg.Address)
		}
		return nil, nil, fmt.Errorf("connecting to %s: %w", cfg.Address, err)
	}

	return client, info, nil
}

// createClient builds the elasticsearch.Client from config.
func createClient(cfg Config) (*elasticsearch.Client, error) {
	transport := &http.Transport{
		MaxIdleConnsPerHost:   10,
		ResponseHeaderTimeout: 11 * time.Minute, // Match skygrep's 11-minute timeout
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: cfg.TLSSkipVerify,
			MinVersion:         tls.VersionTLS12,
		},
	}

	esCfg := elasticsearch.Config{
		Addresses: []string{cfg.Address},
		Transport: transport,
		Header: http.Header{
			"User-Agent": []string{"kcugrep/1.0"},
		},
		// Retry on transient errors
		RetryOnStatus: []int{429, 502, 503, 504},
		MaxRetries:    3,
		RetryBackoff: func(attempt int) time.Duration {
			return time.Duration(1<<uint(attempt)) * time.Second // 1s, 2s, 4s
		},
	}

	if cfg.User != "" && cfg.Password != "" {
		esCfg.Username = cfg.User
		esCfg.Password = cfg.Password
	}

	return elasticsearch.NewClient(esCfg)
}

// getClusterInfo retrieves and parses cluster info from the ES info endpoint.
func getClusterInfo(ctx context.Context, client *elasticsearch.Client) (*ClusterInfo, error) {
	res, err := client.Info(
		client.Info.WithContext(ctx),
	)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode == 401 || res.StatusCode == 403 {
		return nil, &AuthError{StatusCode: res.StatusCode}
	}

	if res.IsError() {
		return nil, fmt.Errorf("cluster info returned %s", res.Status())
	}

	var body struct {
		Version struct {
			Number string `json:"number"`
		} `json:"version"`
		ClusterName string `json:"cluster_name"`
	}

	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("parsing cluster info: %w", err)
	}

	return &ClusterInfo{
		Version:     body.Version.Number,
		ClusterName: body.ClusterName,
	}, nil
}

// handleAuth prompts for credentials and retries connection.
func handleAuth(ctx context.Context, cfg Config) (*elasticsearch.Client, *ClusterInfo, error) {
	maxRetries := 3

	for i := 0; i < maxRetries; i++ {
		if cfg.User == "" || cfg.Password == "" {
			fmt.Fprintln(os.Stderr, "Authentication required. Please provide credentials.")
			user, pass, err := promptCredentials()
			if err != nil {
				return nil, nil, fmt.Errorf("reading credentials: %w", err)
			}
			cfg.User = user
			cfg.Password = pass
		}

		client, err := createClient(cfg)
		if err != nil {
			return nil, nil, fmt.Errorf("creating client: %w", err)
		}

		info, err := getClusterInfo(ctx, client)
		if err != nil {
			if isAuthError(err) {
				fmt.Fprintln(os.Stderr, "Username or password was incorrect, please try again.")
				cfg.User = ""
				cfg.Password = ""
				continue
			}
			return nil, nil, err
		}

		return client, info, nil
	}

	return nil, nil, fmt.Errorf("authentication failed after %d attempts for %s", maxRetries, cfg.Address)
}

// promptCredentials reads username and password from the terminal.
func promptCredentials() (string, string, error) {
	reader := bufio.NewReader(os.Stdin)

	fmt.Fprint(os.Stderr, "Username: ")
	username, err := reader.ReadString('\n')
	if err != nil {
		return "", "", err
	}
	username = strings.TrimSpace(username)

	fmt.Fprint(os.Stderr, "Password: ")
	passwordBytes, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr) // newline after hidden password input
	if err != nil {
		return "", "", err
	}

	return username, string(passwordBytes), nil
}

// AuthError represents an authentication failure from ES.
type AuthError struct {
	StatusCode int
}

func (e *AuthError) Error() string {
	return fmt.Sprintf("authentication required (HTTP %d)", e.StatusCode)
}

// isAuthError checks if an error is an authentication error.
func isAuthError(err error) bool {
	_, ok := err.(*AuthError)
	return ok
}

// isConnectionError checks if an error is a connection-level failure.
func isConnectionError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	return strings.Contains(errStr, "connection refused") ||
		strings.Contains(errStr, "no such host") ||
		strings.Contains(errStr, "network is unreachable") ||
		strings.Contains(errStr, "i/o timeout") ||
		strings.Contains(errStr, "TLS handshake timeout")
}
