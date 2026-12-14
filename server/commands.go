package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/join"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

const healthcheckTimeout = 5 * time.Second

// healthcheck asks the server's /up whether it is up.
func healthcheck() int {
	port, err := config.PortFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "meridian: healthcheck: %v\n", err)
		return 1
	}
	up, err := isUp(port)
	if err != nil {
		fmt.Fprintf(os.Stderr, "meridian: healthcheck: %v\n", err)
		return 1
	}
	if !up {
		return 1
	}
	return 0
}

func isUp(port uint16) (bool, error) {
	client := http.Client{Timeout: healthcheckTimeout}
	resp, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))) + "/up")
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK, nil
}

func setupCode() int {
	secret, err := config.SecretKeyFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "meridian: %v\n", err)
		return proto.ExitConfig
	}
	return printLine(auth.SetupCode(secret))
}

func joinToken(roles string) int {
	valid, err := join.ValidRoles(strings.Split(roles, ","))
	if err != nil {
		fmt.Fprintf(os.Stderr, "meridian: %v\n", err)
		return exitUsage
	}
	token, err := makeJoinToken(valid)
	if err != nil {
		fmt.Fprintf(os.Stderr, "meridian: %v\n", err)
		return 1
	}
	return printLine(token)
}

func makeJoinToken(roles []servers.Role) (string, error) {
	ctx := context.Background()
	url, err := config.DatabaseURLFromEnv()
	if err != nil {
		return "", err
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		return "", err
	}
	defer st.Close()
	tx, err := st.Write(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(context.Background())
	token, err := join.CreateToken(ctx, tx, roles, store.Now())
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return token, nil
}

// resetPassword takes the password from stdin, never the arguments, where ps would show it.
func resetPassword(email string) int {
	password, err := readNewPassword()
	if err != nil {
		fmt.Fprintf(os.Stderr, "meridian: %v\n", err)
		return 1
	}
	ctx := context.Background()
	url, err := config.DatabaseURLFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "meridian: %v\n", err)
		return 1
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		fmt.Fprintf(os.Stderr, "meridian: %v\n", err)
		return 1
	}
	user, err := auth.ResetPassword(ctx, st, email, password)
	st.Close()
	var invalid form.FieldErrors
	switch {
	case err == nil:
		return printLine(fmt.Sprintf("Set a new password for %s; their sessions are signed out.", user.EmailAddress))
	case errors.As(err, &invalid):
		fmt.Fprintf(os.Stderr, "meridian: the password %s\n", invalid["password"][0])
		return exitUsage
	case errors.Is(err, auth.ErrNoUser):
		fmt.Fprintln(os.Stderr, "meridian: no user has that email address")
		return 1
	}
	fmt.Fprintf(os.Stderr, "meridian: %v\n", err)
	return 1
}

// readNewPassword reads the password piped in, or in a terminal asks for it twice without showing
// it.
func readNewPassword() (string, error) {
	stdin := bufio.NewReader(os.Stdin)
	if !proto.IsTerminal(os.Stdin) {
		password, err := readSecretLine(stdin)
		if errors.Is(err, io.EOF) {
			return "", errors.New("no password on stdin: pipe one in, or run with docker exec -it")
		}
		return password, err
	}
	if stty("-echo") {
		defer stty("echo")
	} else {
		fmt.Fprintln(os.Stderr, "meridian: can't hide what you type; it will show")
	}
	fmt.Fprint(os.Stderr, "New password: ")
	first, err := readSecretLine(stdin)
	if errors.Is(err, io.EOF) {
		return "", errors.New("no password given")
	}
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "\nAgain: ")
	second, err := readSecretLine(stdin)
	if errors.Is(err, io.EOF) {
		return "", errors.New("no password given")
	}
	if err != nil {
		return "", err
	}
	fmt.Fprintln(os.Stderr)
	if first != second {
		return "", errors.New("the two passwords don't match")
	}
	return first, nil
}

// readSecretLine reads one line without its line ending, keeping other whitespace as the sign-in
// form does. It is io.EOF when the input has ended.
func readSecretLine(stdin *bufio.Reader) (string, error) {
	line, err := stdin.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read the password: %w", err)
	}
	if line == "" {
		return "", io.EOF
	}
	if trimmed, ok := strings.CutSuffix(line, "\n"); ok {
		line = strings.TrimSuffix(trimmed, "\r")
	}
	return line, nil
}

// stty changes the terminal's settings, and is whether it could.
func stty(setting string) bool {
	command := exec.Command("stty", setting)
	command.Stdin = os.Stdin
	return command.Run() == nil
}

func printTypes() int {
	if _, err := io.WriteString(os.Stdout, model.Typescript()); err != nil {
		fmt.Fprintf(os.Stderr, "meridian: write the types: %v\n", err)
		return 1
	}
	return 0
}

func printLine(value string) int {
	if _, err := fmt.Fprintln(os.Stdout, value); err != nil {
		fmt.Fprintf(os.Stderr, "meridian: %v\n", err)
		return 1
	}
	return 0
}
