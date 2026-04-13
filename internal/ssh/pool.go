package ssh

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/khillaripramod/koti/internal/config"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Client wraps a single SSH connection.
type Client struct {
	Host   config.Host
	client *gossh.Client
}

// Pool holds all SSH connections for a session.
type Pool struct {
	clients []*Client
}

// ConnectOptions configures how the pool dials hosts.
type ConnectOptions struct {
	Identity              string
	Port                  int // overrides per-host port when nonzero
	KnownHostsFile        string
	StrictHostKeyChecking bool
}

// New dials all hosts concurrently and returns the Pool plus any per-host errors.
func New(hosts []config.Host, opts ConnectOptions) (*Pool, []error) {
	type result struct {
		idx int
		c   *Client
		err error
	}
	ch := make(chan result, len(hosts))
	for i, h := range hosts {
		go func(idx int, host config.Host) {
			c, err := dial(host, opts)
			ch <- result{idx, c, err}
		}(i, h)
	}

	clients := make([]*Client, len(hosts))
	var errs []error
	for range hosts {
		r := <-ch
		if r.err != nil {
			errs = append(errs, fmt.Errorf("host %s: %w", hosts[r.idx].Name, r.err))
		} else {
			clients[r.idx] = r.c
		}
	}
	return &Pool{clients: clients}, errs
}

// Clients returns all successfully connected clients.
func (p *Pool) Clients() []*Client {
	var out []*Client
	for _, c := range p.clients {
		if c != nil {
			out = append(out, c)
		}
	}
	return out
}

// Close tears down all connections.
func (p *Pool) Close() {
	for _, c := range p.clients {
		if c != nil {
			c.Close()
		}
	}
}

// Close closes the underlying SSH connection.
func (c *Client) Close() {
	if c.client != nil {
		c.client.Close()
	}
}

// StartShell opens an interactive shell session.
// onOutput is called (from a goroutine) for each chunk of stdout/stderr.
// Returns a WriteCloser wired to the session's stdin.
func (c *Client) StartShell(onOutput func(string)) (io.WriteCloser, error) {
	sess, err := c.client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("new session: %w", err)
	}

	modes := gossh.TerminalModes{
		gossh.ECHO:          0,
		gossh.TTY_OP_ISPEED: 115200,
		gossh.TTY_OP_OSPEED: 115200,
	}
	if err := sess.RequestPty("xterm-256color", 40, 220, modes); err != nil {
		sess.Close()
		return nil, fmt.Errorf("pty: %w", err)
	}

	stdin, err := sess.StdinPipe()
	if err != nil {
		sess.Close()
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}

	pr, pw := io.Pipe()
	sess.Stdout = pw
	sess.Stderr = pw

	if err := sess.Shell(); err != nil {
		sess.Close()
		return nil, fmt.Errorf("shell: %w", err)
	}

	// pump output to caller
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := pr.Read(buf)
			if n > 0 {
				onOutput(string(buf[:n]))
			}
			if err != nil {
				break
			}
		}
	}()

	// close pipe when session ends
	go func() {
		sess.Wait() //nolint:errcheck
		pw.Close()
	}()

	return stdin, nil
}

func dial(host config.Host, opts ConnectOptions) (*Client, error) {
	authMethods, err := buildAuthMethods(opts.Identity)
	if err != nil {
		return nil, err
	}

	var hostKeyCallback gossh.HostKeyCallback
	if opts.StrictHostKeyChecking && opts.KnownHostsFile != "" {
		hostKeyCallback, err = knownhosts.New(opts.KnownHostsFile)
		if err != nil {
			return nil, fmt.Errorf("known_hosts: %w", err)
		}
	} else {
		hostKeyCallback = gossh.InsecureIgnoreHostKey() //nolint:gosec
	}

	port := host.Port
	if opts.Port != 0 {
		port = opts.Port
	}
	if port == 0 {
		port = 22
	}

	cfg := &gossh.ClientConfig{
		User:            host.User,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         10 * time.Second,
	}

	addr := net.JoinHostPort(host.Addr, fmt.Sprintf("%d", port))
	client, err := gossh.Dial("tcp", addr, cfg)
	if err != nil {
		var keyErr *knownhosts.KeyError
		if errors.As(err, &keyErr) && len(keyErr.Want) == 0 {
			return nil, fmt.Errorf("dial: host key is unknown for %s; add it to known_hosts or disable strict_host_key_checking", addr)
		}
		identityInfo := opts.Identity
		if identityInfo == "" {
			identityInfo = "(auto)"
		}
		return nil, fmt.Errorf("dial: user=%s identity=%s: %w", host.User, identityInfo, err)
	}
	return &Client{Host: host, client: client}, nil
}

func buildAuthMethods(identityFile string) ([]gossh.AuthMethod, error) {
	var methods []gossh.AuthMethod

	// 1. explicit key file, or auto-discover common locations
	explicitIdentity := identityFile != ""
	if identityFile == "" {
		home, _ := os.UserHomeDir()
		for _, candidate := range []string{
			home + "/.ssh/id_ed25519",
			home + "/.ssh/id_ecdsa",
			home + "/.ssh/id_rsa",
		} {
			if _, err := os.Stat(candidate); err == nil {
				identityFile = candidate
				break
			}
		}
	}
	if identityFile != "" {
		key, err := os.ReadFile(identityFile) // #nosec G304 — user-controlled key path
		if err != nil {
			return nil, fmt.Errorf("read identity %s: %w", identityFile, err)
		}
		signer, err := gossh.ParsePrivateKey(key)
		if err != nil {
			return nil, fmt.Errorf("parse key: %w", err)
		}
		methods = append(methods, gossh.PublicKeys(signer))
	}

	// 2. ssh-agent fallback, but only when identity wasn't explicitly provided.
	// This avoids server-side MaxAuthTries issues when users pass -i and expect identities-only behavior.
	if !explicitIdentity {
		if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
			conn, err := net.Dial("unix", sock)
			if err == nil {
				methods = append(methods, gossh.PublicKeysCallback(agent.NewClient(conn).Signers))
			}
		}
	}

	if len(methods) == 0 {
		return nil, fmt.Errorf("no SSH auth method available: set SSH_AUTH_SOCK or provide a key file with -i")
	}
	return methods, nil
}
