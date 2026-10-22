package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/T4ko0522/irodori-interface/internal/api"
	"github.com/T4ko0522/irodori-interface/internal/auth"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func flags(name string) *flag.FlagSet { return flag.NewFlagSet(name, flag.ContinueOnError) }
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: irodori serve | keygen | keys add/list/revoke | request")
	}
	switch args[0] {
	case "serve":
		return serve(args[1:])
	case "keygen":
		return keygen(args[1:])
	case "keys":
		return keys(args[1:])
	case "request":
		return request(args[1:])
	default:
		return errors.New("unknown command")
	}
}
func secureWrite(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}
func keygen(args []string) error {
	f := flags("keygen")
	privatePath := f.String("private", "", "PKCS8 PEM output (must not exist)")
	publicPath := f.String("public", "", "PKIX PEM output (must not exist)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *privatePath == "" || *publicPath == "" || *privatePath == *publicPath {
		return errors.New("distinct --private and --public paths required")
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	pr, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return err
	}
	pu, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		return err
	}
	if err = secureWrite(*privatePath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pr})); err != nil {
		return err
	}
	if err = secureWrite(*publicPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pu})); err != nil {
		_ = os.Remove(*privatePath)
		return err
	}
	return nil
}
func readPEM(path, kind string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(b)
	if block == nil || block.Type != kind || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("invalid PEM key")
	}
	return block.Bytes, nil
}
func keys(args []string) error {
	if len(args) == 0 {
		return errors.New("keys add | list | revoke")
	}
	f := flags("keys " + args[0])
	dir := f.String("data-dir", "data", "server data directory")
	id := f.String("id", "", "key ID")
	name := f.String("name", "", "key display name")
	path := f.String("public", "", "Ed25519 PKIX PEM public key")
	role := f.String("role", string(auth.RoleAdmin), "key role: admin or generation")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if err := ensureDataDir(*dir); err != nil {
		return err
	}
	a, err := auth.Open(filepath.Join(*dir, "auth.sqlite"), "local-admin", nil)
	if err != nil {
		return err
	}
	defer a.Close()
	switch args[0] {
	case "add":
		b, err := readPEM(*path, "PUBLIC KEY")
		if err != nil {
			return err
		}
		v, err := x509.ParsePKIXPublicKey(b)
		if err != nil {
			return err
		}
		pub, ok := v.(ed25519.PublicKey)
		if !ok {
			return errors.New("Ed25519 public key required")
		}
		return a.AddWithRole(*id, *name, pub, auth.Role(*role))
	case "list":
		ks, err := a.Keys()
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(ks)
	case "revoke":
		return a.Revoke(*id)
	default:
		return errors.New("unknown keys command")
	}
}
func serve(args []string) error {
	f := flags("serve")
	dir := f.String("data-dir", "data", "persistent directory")
	listen := f.String("listen", "127.0.0.1:8080", "loopback IP:port")
	authority := f.String("authority", "127.0.0.1:8080", "signed external host[:port]")
	socket := f.String("socket", "", "worker socket (defaults to data-dir/worker.sock)")
	queue := f.Int("queue-limit", 16, "maximum queued generations")
	corsOrigins := f.String("cors-origins", "", "comma-separated allowed Web origins")
	if err := f.Parse(args); err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(*listen)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return errors.New("listen must use a loopback IP")
	}
	if *queue < 1 || *queue > 1000 {
		return errors.New("queue-limit must be 1..1000")
	}
	absolute, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if err = ensureDataDir(absolute); err != nil {
		return err
	}
	lease, err := os.OpenFile(filepath.Join(absolute, "server.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lease.Close()
	if err = syscall.Flock(int(lease.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("another API server holds the data directory")
	}
	defer syscall.Flock(int(lease.Fd()), syscall.LOCK_UN)
	if *socket == "" {
		*socket = filepath.Join(absolute, "worker.sock")
	}
	a, err := auth.Open(filepath.Join(absolute, "auth.sqlite"), *authority, nil)
	if err != nil {
		return err
	}
	defer a.Close()
	app, err := api.Open(api.Config{DataDir: absolute, WorkerSocket: *socket, QueueLimit: *queue, KeyID: auth.KeyID, Role: auth.KeyRole})
	if err != nil {
		return err
	}
	defer app.Close()
	var origins []string
	if *corsOrigins != "" {
		for _, origin := range strings.Split(*corsOrigins, ",") {
			origins = append(origins, strings.TrimSpace(origin))
		}
	}
	handler, err := auth.CORS(origins, a.Wrap(app.Handler()))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() { app.Run(ctx); close(done) }()
	srv := &http.Server{Addr: *listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 330 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	fmt.Fprintln(os.Stderr, "Irodori API listening on", *listen)
	select {
	case err = <-errCh:
		stop()
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	<-done
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
func request(args []string) error {
	f := flags("request")
	address := f.String("url", "", "full endpoint URL")
	method := f.String("method", "GET", "HTTP method")
	id := f.String("key-id", "", "registered key ID")
	privatePath := f.String("private", "", "PKCS8 PEM private key")
	bodyPath := f.String("body", "", "JSON request file")
	idem := f.String("idempotency-key", "", "generation retry key")
	output := f.String("output", "", "response output file (must not exist)")
	if err := f.Parse(args); err != nil {
		return err
	}
	u, err := url.Parse(*address)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return errors.New("valid URL without credentials or fragment required")
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || ip == nil || !ip.IsLoopback() {
			return errors.New("HTTPS required except for loopback IPs")
		}
	}
	b, err := readPEM(*privatePath, "PRIVATE KEY")
	if err != nil {
		return err
	}
	pk, err := x509.ParsePKCS8PrivateKey(b)
	if err != nil {
		return err
	}
	private, ok := pk.(ed25519.PrivateKey)
	if !ok {
		return errors.New("Ed25519 private key required")
	}
	var body []byte
	if *bodyPath != "" {
		file, err := os.Open(*bodyPath)
		if err != nil {
			return err
		}
		body, err = io.ReadAll(io.LimitReader(file, auth.MaxBody+1))
		file.Close()
		if err != nil {
			return err
		}
		if len(body) > auth.MaxBody {
			return errors.New("body exceeds 32 MiB")
		}
	}
	r, err := http.NewRequest(*method, u.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	if len(body) > 0 {
		r.Header.Set("Content-Type", "application/json")
	}
	if *idem != "" {
		r.Header.Set("Idempotency-Key", *idem)
	}
	nonce := make([]byte, 24)
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	if err = auth.Sign(r, body, *id, private, time.Now(), base64.RawURLEncoding.EncodeToString(nonce)); err != nil {
		return err
	}
	client := http.Client{Timeout: 330 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var dest io.Writer = os.Stdout
	if *output != "" {
		file, e := os.OpenFile(*output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		defer file.Close()
		dest = file
	}
	if _, err = io.Copy(dest, res.Body); err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("HTTP status %d", res.StatusCode)
	}
	return nil
}

func ensureDataDir(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if filepath.Dir(absolute) == absolute {
		return errors.New("filesystem root cannot be a data directory")
	}
	if err := os.MkdirAll(absolute, 0700); err != nil {
		return err
	}
	st, err := os.Lstat(absolute)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return errors.New("data directory must not be a symlink")
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return err
	}
	if filepath.Dir(resolved) == resolved {
		return errors.New("filesystem root cannot be a data directory")
	}
	return os.Chmod(absolute, 0700)
}
