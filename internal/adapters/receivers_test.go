package adapters

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/kit/go/ai/ext"
)

// receiverExt is an extension that hosts receivers.
type receiverExt struct {
	name    string
	started int
	err     error
}

func (e *receiverExt) Meta() ext.Metadata           { return ext.Metadata{Name: e.name} }
func (e *receiverExt) Capabilities() ext.Capability { return ext.CapRegistry }
func (e *receiverExt) Init(context.Context) error   { return nil }
func (e *receiverExt) Close() error                 { return nil }
func (e *receiverExt) StartReceivers(context.Context) error {
	e.started++
	return e.err
}

// plainExt hosts none.
type plainExt struct{ receiverExt }

func (e *plainExt) StartReceivers() {}

func TestManagerStartReceiversReachesOnlyReceiverHosts(t *testing.T) {
	m := NewManager()
	a := &receiverExt{name: "a"}
	b := &receiverExt{name: "b", err: errors.New("b cannot start")}
	plain := &plainExt{receiverExt{name: "plain"}}
	m.Add(a)
	m.Add(b)
	m.Add(plain)
	require.NoError(t, m.InitAll(t.Context()))

	err := m.StartReceivers(t.Context())

	require.Error(t, err, "a host's failure is reported")
	assert.Contains(t, err.Error(), "b cannot start")
	assert.Equal(t, 1, a.started, "one host failing does not stop the next")
	assert.Equal(t, 1, b.started)
	assert.Zero(t, plain.started)
}

func TestInitAndRegisterRoutesStartNoReceiver(t *testing.T) {
	a := &receiverExt{name: "a"}
	m := NewManager()
	m.Add(a)
	require.NoError(t, m.InitAll(t.Context()))
	assert.Zero(t, a.started, "starting extensions is not starting receivers")
}
