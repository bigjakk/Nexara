package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/bigjakk/nexara/internal/api"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/app"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/castore"
	"github.com/bigjakk/nexara/internal/config"
	"github.com/bigjakk/nexara/internal/db"
	gen "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/passwordreset"
	proxsyslog "github.com/bigjakk/nexara/internal/syslog"
	"github.com/bigjakk/nexara/pkg/redisutil"
)

const resetPasswordUsage = `Usage: nexara reset-password [--disable-2fa] [--activate] [--revoke-api-keys] <email>

Sets a new password on a local account, for someone who can no longer sign in:

  docker exec -it nexara /nexara reset-password admin@example.com

On a terminal it asks for the password twice, without echo; otherwise it reads one
line from standard input. It ends every session of the account, clears its sign-in
lock and records the reset in the audit log. API keys keep working unless
--revoke-api-keys is given. LDAP and single sign-on accounts are reset in their
directory or at their provider.

Flags:
`

// redisFollowUpWait bounds the Redis steps after the reset: the clear of the sign-in
// lock and the delete of the ended sessions' rows.
const redisFollowUpWait = 5 * time.Second

// syslogFlushWait bounds the sending of the reset's audit rows to the syslog collector
// before the command exits: a dial (5 s) and a write, with room to spare.
const syslogFlushWait = 10 * time.Second

// runResetPasswordCLI implements `nexara reset-password` (internal/passwordreset) and
// returns its exit status: 0 done, 1 refused or failed, 2 a usage error. The password
// never comes from the arguments, and neither it nor its hash is ever printed.
func runResetPasswordCLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		printf(stderr, "%s", resetPasswordUsage)
		fs.PrintDefaults()
	}
	var opts passwordreset.Options
	fs.BoolVar(&opts.Disable2FA, "disable-2fa", false, "also remove the account's two-factor authentication and recovery codes")
	fs.BoolVar(&opts.Activate, "activate", false, "also reactivate the account if it is deactivated")
	fs.BoolVar(&opts.RevokeAPIKeys, "revoke-api-keys", false, "also revoke every API key of the account")
	// Flags may come before or after the address.
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(positional) != 1 {
		printf(stderr, "reset-password: give exactly one email address\n\n")
		fs.Usage()
		return 2
	}

	// The server's own settings, read-only: a secret is never generated or written here.
	cfg, err := config.LoadForCommand()
	if err != nil {
		printf(stderr, "reset-password: %v\n", err)
		return 1
	}
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	pool, err := db.ConnectWithRetry(ctx, cfg.DatabaseURL, logger)
	if err != nil {
		printf(stderr, "reset-password: %v\n", err)
		return 1
	}
	defer pool.Close()

	// The audit rows reach the syslog collector as the server's do: the same setting, a
	// forwarder of its own, and the rows sent once the reset has committed.
	fwd := proxsyslog.NewForwarder(logger.With("component", "syslog"))
	flushed := false
	flush := func() {
		if !flushed {
			flushed = true
			flushSyslog(fwd, stderr)
		}
	}
	defer flush() // on every way out
	if err := castore.Load(ctx, gen.New(pool).ListTrustedCAPEMs); err != nil {
		printf(stderr, "reset-password: warning: %v; a syslog collector with a private CA's certificate is not trusted\n", err)
	}
	if err := api.ConfigureSyslogForwarder(ctx, gen.New(pool), fwd); err != nil {
		printf(stderr, "reset-password: warning: syslog forwarding is not working (%v); the audit log keeps the record\n", err)
	}
	pub := app.NewCLIPublisher(logger, fwd) // no Redis: the rows are forwarded, not announced

	res, err := passwordreset.Reset(ctx, pool, pub, positional[0], opts, func(account string) (string, error) {
		return readNewPassword(stderr, account)
	})
	if err != nil {
		printf(stderr, "reset-password: %v\n", err)
		return 1
	}

	lock := "sign-in lock cleared"
	if err := clearSignInLock(ctx, cfg, gen.New(pool), res); err != nil {
		printf(stderr, "reset-password: warning: the account's sign-in lock, if any, was not cleared (%v); "+
			"a lock ends by itself within 15 minutes\n", err)
		lock = "sign-in lock NOT cleared"
	}
	flush() // before the summary, so that its warnings come first

	var done []string
	if res.Activated {
		done = append(done, "account reactivated")
	}
	done = append(done, plural(int64(len(res.Revoked)), "session")+" ended", lock)
	switch {
	case res.TwoFactorRemoved:
		done = append(done, "2FA removed")
	case res.User.TotpSecret.Valid:
		done = append(done, "2FA left on")
	default:
		done = append(done, "no 2FA")
	}
	switch {
	case opts.RevokeAPIKeys:
		done = append(done, plural(res.APIKeys, "API key")+" revoked")
	case res.APIKeys > 0:
		done = append(done, plural(res.APIKeys, "API key")+" still valid (--revoke-api-keys revokes them)")
	default:
		done = append(done, "no API keys")
	}
	printf(stdout, "Password reset for %s: %s.\n", res.User.Email, strings.Join(done, ", "))
	return 0
}

func plural(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// flushSyslog sends what the forwarder holds, for at most syslogFlushWait, and stops
// it. A record it could not send is in the audit log: a warning, never a failure.
func flushSyslog(fwd *proxsyslog.Forwarder, stderr io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), syslogFlushWait)
	defer cancel()
	if !fwd.Shutdown(ctx) || fwd.Dropped() > 0 {
		printf(stderr, "reset-password: warning: not every audit record reached the syslog collector; the audit log has them\n")
	}
}

// clearSignInLock lifts the account's sign-in lock (handlers.ClearSignInLockout) and
// deletes the Redis rows of the sessions the reset ended, which nothing reads. An
// error is about the lock, for a warning: the reset itself is done.
func clearSignInLock(ctx context.Context, cfg *config.Config, q *gen.Queries, res passwordreset.Result) error {
	if cfg.RedisURL == "" {
		return errors.New("REDIS_URL is not set")
	}
	if cfg.JWTSecret == "" {
		// The lock's keys are a digest keyed with it (handlers.loginSubject).
		return errors.New("the server's JWT secret is not readable here: neither JWT_SECRET nor the secrets file in DATA_DIR holds one")
	}
	rdb, err := redisutil.NewClientLazy(cfg.RedisURL)
	if err != nil {
		return errors.New("REDIS_URL is not a valid Redis URL") // not err, which can quote the URL and its password
	}
	defer rdb.Close()
	ctx, cancel := context.WithTimeout(ctx, redisFollowUpWait)
	defer cancel()
	if err := handlers.ClearSignInLockout(ctx, rdb, auth.NewJWTService(cfg.JWTSecret, 0, 0), res.User.Email); err != nil {
		return err
	}
	_, _ = redisutil.BoundedByContext(ctx, func(ctx context.Context) (struct{}, error) {
		auth.NewSessionManager(q, rdb).ForgetSessions(ctx, res.Revoked)
		return struct{}{}, nil
	})
	return nil
}

// readNewPassword reads the new password from standard input: on a terminal, twice
// and without echo, and the two must match; otherwise one line, from a script.
func readNewPassword(prompt io.Writer, account string) (string, error) {
	in := bufio.NewReader(os.Stdin)
	if !stdinIsTerminal() {
		password, err := readLine(in)
		if err != nil {
			return "", errors.New("no new password on standard input: run it with docker exec -it to be asked for one, or pipe one in with -i")
		}
		return password, nil
	}
	// Echo goes off before the first prompt, which also drops anything typed ahead of
	// it (on screen already), and stays off across both.
	return withoutEcho(func() (string, error) {
		ask := func(question string) (string, error) {
			printf(prompt, "%s", question)
			defer printf(prompt, "\n") // for the Enter the terminal did not echo
			return readLine(in)
		}
		first, err := ask("New password for " + account + ": ")
		if err != nil {
			return "", fmt.Errorf("new password not read: %w", err)
		}
		second, err := ask("Repeat it: ")
		if err != nil {
			return "", fmt.Errorf("new password not read: %w", err)
		}
		if first != second {
			return "", errors.New("the two passwords differ, so nothing was changed")
		}
		return first, nil
	})
}

// readLine is the next line of r without its line ending, or at the end of the input
// what is left of it.
func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
}
