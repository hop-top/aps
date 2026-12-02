package core

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/logging"
)

func TestRunCommandWithIO_CapturesStreamsAndStdin(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmpDir)
	t.Setenv("HOME", tmpDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "xdg"))

	require.NoError(t, CreateProfile("io-test", Profile{DisplayName: "IO Test"}))

	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader("hello-from-stdin")

	err := RunCommandWithIO(
		context.Background(),
		"io-test",
		"sh",
		[]string{"-c", `data=$(cat); printf "OUT:%s:%s" "$APS_PROFILE_ID" "$data"; printf "ERR:%s" "$data" >&2`},
		nil,
		stdin,
		&stdout,
		&stderr,
	)
	require.NoError(t, err)
	// Output has no trailing newline; verifying it arrives proves StreamWriter.Close flushed.
	assert.Equal(t, "OUT:io-test:hello-from-stdin", stdout.String())
	assert.Equal(t, "ERR:hello-from-stdin", stderr.String())
}

func TestRunCommandWithIO_NilStreams(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmpDir)
	t.Setenv("HOME", tmpDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "xdg"))

	require.NoError(t, CreateProfile("nil-io", Profile{DisplayName: "Nil IO"}))

	// Nil stdin must read /dev/null (immediate EOF) rather than blocking on os.Stdin.
	var stdout bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := RunCommandWithIO(ctx, "nil-io", "sh", []string{"-c", `cat; echo done`}, nil, nil, &stdout, nil)
	require.NoError(t, err)
	assert.Equal(t, "done\n", stdout.String())

	// All nil streams (stdin, stdout, stderr) must succeed cleanly.
	err = RunCommandWithIO(ctx, "nil-io", "sh", []string{"-c", `echo out; echo err >&2`}, nil, nil, nil, nil)
	require.NoError(t, err)
}

func TestRunCommandWithIO_RedactsSecretsOnNonTTY(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmpDir)
	t.Setenv("HOME", tmpDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "xdg"))
	t.Setenv(logging.EnvBypass, "")

	require.NoError(t, CreateProfile("redact-io", Profile{DisplayName: "Redact IO"}))

	const secret = "sk-proj-1234567890abcdefghij1234567890abcdefghijklmnop"
	dir, err := GetProfileDir("redact-io")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "secrets.env"), []byte("OPENAI_API_KEY="+secret+"\n"), 0o600))

	var stdout, stderr bytes.Buffer
	err = RunCommandWithIO(
		context.Background(),
		"redact-io",
		"sh",
		[]string{"-c", `printf "OPENAI_API_KEY=%s" "$OPENAI_API_KEY"; printf "OPENAI_API_KEY=%s" "$OPENAI_API_KEY" >&2`},
		nil,
		nil,
		&stdout,
		&stderr,
	)
	require.NoError(t, err)
	assert.NotContains(t, stdout.String(), secret, "secret leaked to captured stdout")
	assert.NotContains(t, stderr.String(), secret, "secret leaked to captured stderr")
	assert.Contains(t, stdout.String(), "<")
	assert.Contains(t, stderr.String(), "<")
}

func TestRunCommandWithIO_ConcurrentStreamCaptureAndRedaction(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmpDir)
	t.Setenv("HOME", tmpDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "xdg"))
	t.Setenv(logging.EnvBypass, "")

	const workers = 4
	secrets := make([]string, workers)
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("worker-%d", i)
		require.NoError(t, CreateProfile(id, Profile{DisplayName: id}))
		secrets[i] = fmt.Sprintf("sk-proj-1234567890abcdefghij1234567890abcdefghi%03d", i)
		dir, err := GetProfileDir(id)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "secrets.env"), []byte("OPENAI_API_KEY="+secrets[i]+"\n"), 0o600))
	}

	outs := make([]bytes.Buffer, workers)
	errs := make([]bytes.Buffer, workers)
	runErrs := make([]error, workers)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("worker-%d", idx)
			in := strings.NewReader(fmt.Sprintf("payload-%d", idx))
			runErrs[idx] = RunCommandWithIO(
				context.Background(),
				id,
				"sh",
				[]string{"-c", `msg=$(cat); printf "ID=%s MSG=%s OPENAI_API_KEY=%s\n" "$APS_PROFILE_ID" "$msg" "$OPENAI_API_KEY"; printf "E=%s\n" "$APS_PROFILE_ID" >&2`},
				nil,
				in,
				&outs[idx],
				&errs[idx],
			)
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("worker-%d", i)
		require.NoError(t, runErrs[i], "worker %d failed", i)
		gotOut := outs[i].String()
		gotErr := errs[i].String()

		assert.Contains(t, gotOut, fmt.Sprintf("ID=%s MSG=payload-%d", id, i))
		assert.Equal(t, fmt.Sprintf("E=%s\n", id), gotErr)
		assert.NotContains(t, gotOut, secrets[i], "worker %d secret leaked", i)

		for j := 0; j < workers; j++ {
			if j == i {
				continue
			}
			assert.NotContains(t, gotOut, fmt.Sprintf("worker-%d", j), "cross-stream bleed from worker-%d into worker-%d", j, i)
		}
	}
}

func TestRunCommandWithIO_ContextCancel(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmpDir)
	t.Setenv("HOME", tmpDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "xdg"))

	require.NoError(t, CreateProfile("cancel-io", Profile{DisplayName: "Cancel IO"}))

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	err := RunCommandWithIO(ctx, "cancel-io", "sleep", []string{"10"}, nil, nil, nil, nil)
	require.Error(t, err)
}
