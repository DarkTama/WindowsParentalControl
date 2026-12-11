// Command e2eclient is a development tool for the end-to-end check: a stand-in
// for the parent's phone. It holds a virtual passkey (kept in a JSON state
// file), enrols it from an invite link, signs in, and sends one request with the
// admin session. It talks to a pcserver run with PCS_TLS_MODE=dev and skips
// certificate checks, so it must never be pointed at a real domain.
//
//	e2eclient -origin https://localhost:8443 -state s.json enrol 'https://localhost:8443/enroll#TOKEN'
//	e2eclient -origin https://localhost:8443 -state s.json call GET /api/admin/devices
//	echo 'GET /api/admin/devices' | e2eclient -origin https://localhost:8443 -state s.json script
//	e2eclient -origin https://localhost:8443 -state s.json call POST /api/admin/devices/revoke '{"id":"..."}'
//
// call prints the HTTP status on the first line and the body after it; script signs in once and
// answers one line per request line.
package main

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/descope/virtualwebauthn"
)

type state struct {
	Authenticator virtualwebauthn.Authenticator `json:"authenticator"`
	Credential    virtualwebauthn.Credential    `json:"credential"`
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("e2eclient", flag.ContinueOnError)
	fs.SetOutput(stderr)
	origin := fs.String("origin", "", "VPS origin, for example https://localhost:8443")
	statePath := fs.String("state", "", "file that keeps the virtual passkey")
	remember := fs.Bool("remember", false, "ask for a 30-day session")
	if err := fs.Parse(args); err != nil || *origin == "" || *statePath == "" || fs.NArg() < 1 {
		fmt.Fprintln(stderr, "usage: e2eclient -origin URL -state FILE enrol INVITE | call METHOD PATH [JSON]")
		return 2
	}
	u, err := url.Parse(*origin)
	if err != nil || u.Scheme != "https" || u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
		fmt.Fprintln(stderr, "e2eclient only talks to a local dev server")
		return 2
	}
	jar, _ := cookiejar.New(nil)
	c := &client{
		origin: strings.TrimRight(*origin, "/"),
		http: &http.Client{
			Timeout: 20 * time.Second, Jar: jar,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, // dev certificate
		},
		rp: virtualwebauthn.RelyingParty{Name: "Parental Control", ID: u.Hostname(), Origin: strings.TrimRight(*origin, "/")},
	}
	rest := fs.Args()
	switch rest[0] {
	case "enrol":
		if len(rest) < 2 {
			fmt.Fprintln(stderr, "enrol needs the invite link")
			return 2
		}
		if err := c.enrol(*statePath, rest[1]); err != nil {
			fmt.Fprintln(stderr, "enrol:", err)
			return 1
		}
		fmt.Fprintln(stdout, "enrolled")
		return 0
	case "call":
		if len(rest) < 3 {
			fmt.Fprintln(stderr, "call needs METHOD PATH")
			return 2
		}
		body := ""
		if len(rest) > 3 {
			body = rest[3]
		}
		if err := c.login(*statePath, *remember); err != nil {
			fmt.Fprintln(stderr, "login:", err)
			return 1
		}
		status, out, err := c.do(rest[1], rest[2], body)
		if err != nil {
			fmt.Fprintln(stderr, "call:", err)
			return 1
		}
		fmt.Fprintf(stdout, "%d\n%s\n", status, out)
		return 0
	case "script":
		// One sign-in, then one request per line of stdin: METHOD PATH [JSON]. Each answer is "status body" on one line.
		if err := c.login(*statePath, *remember); err != nil {
			fmt.Fprintln(stderr, "login:", err)
			return 1
		}
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.SplitN(line, " ", 3)
			if len(parts) < 2 {
				fmt.Fprintln(stderr, "bad line:", line)
				return 2
			}
			body := ""
			if len(parts) == 3 {
				body = parts[2]
			}
			status, out, err := c.do(parts[0], parts[1], body)
			if err != nil {
				fmt.Fprintln(stderr, "call:", err)
				return 1
			}
			fmt.Fprintf(stdout, "%s %s -> %d %s\n", parts[0], parts[1], status, strings.ReplaceAll(out, "\n", " "))
		}
		return 0
	}
	fmt.Fprintln(stderr, "unknown command", rest[0])
	return 2
}

type client struct {
	origin string
	http   *http.Client
	rp     virtualwebauthn.RelyingParty
}

func (c *client) do(method, path, body string) (int, string, error) {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, c.origin+path, rdr)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Origin", c.origin)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	return res.StatusCode, strings.TrimSpace(string(b)), nil
}

func (c *client) post(path string, v any) (int, string, error) {
	b, _ := json.Marshal(v)
	return c.do("POST", path, string(b))
}

func (c *client) enrol(statePath, invite string) error {
	token := invite
	if i := strings.LastIndex(invite, "#"); i >= 0 {
		token = invite[i+1:]
	}
	// A new virtual authenticator each time: enrolling again makes a second passkey.
	st := &state{Authenticator: virtualwebauthn.NewAuthenticator(), Credential: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)}
	code, body, err := c.post("/auth/enroll/begin", map[string]any{"token": token})
	if err != nil || code != 200 {
		return fmt.Errorf("begin: %d %s %v", code, body, err)
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(body)
	if err != nil {
		return err
	}
	st.Authenticator.Options.UserHandle = []byte(opts.UserID) // a discoverable credential returns its user handle
	resp := virtualwebauthn.CreateAttestationResponse(c.rp, st.Authenticator, st.Credential, *opts)
	st.Authenticator.AddCredential(st.Credential)
	code, body, err = c.post("/auth/enroll/finish", map[string]any{"token": token, "name": "E2E virtual phone", "credential": json.RawMessage(resp)})
	if err != nil || code != 200 {
		return fmt.Errorf("finish: %d %s %v", code, body, err)
	}
	return saveState(statePath, st)
}

func (c *client) login(statePath string, remember bool) error {
	st, err := loadState(statePath)
	if err != nil {
		return err
	}
	code, body, err := c.post("/auth/login/begin", map[string]any{})
	if err != nil || code != 200 {
		return fmt.Errorf("begin: %d %s %v", code, body, err)
	}
	opts, err := virtualwebauthn.ParseAssertionOptions(body)
	if err != nil {
		return err
	}
	st.Credential.Counter++
	resp := virtualwebauthn.CreateAssertionResponse(c.rp, st.Authenticator, st.Credential, *opts)
	code, body, err = c.post("/auth/login/finish", map[string]any{"credential": json.RawMessage(resp), "remember": remember})
	if err != nil || code != 200 {
		return fmt.Errorf("finish: %d %s %v", code, body, err)
	}
	return saveState(statePath, st)
}

func loadState(path string) (*state, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var st state
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func saveState(path string, st *state) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
