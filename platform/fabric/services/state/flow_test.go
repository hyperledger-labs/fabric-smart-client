/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	commsession "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

type mockSession struct {
	info     view.SessionInfo
	recv     <-chan *view.Message
	sendErr  error
	sent     [][]byte
	sentErrs [][]byte
}

func (m *mockSession) Info() view.SessionInfo { return m.info }

func (m *mockSession) Send(_ context.Context, payload []byte) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	m.sent = append(m.sent, append([]byte(nil), payload...))
	return nil
}

func (m *mockSession) SendError(_ context.Context, payload []byte) error {
	m.sentErrs = append(m.sentErrs, append([]byte(nil), payload...))
	return nil
}

func (m *mockSession) Receive() <-chan *view.Message { return m.recv }

func (*mockSession) Close() {}

type mockViewContext struct {
	session      view.Session
	getSessionFn func(caller view.View, party view.Identity, boundToViews ...view.View) (view.Session, error)
	runViewFn    func(v view.View, opts ...view.RunViewOption) (any, error)
	getServiceFn func(v any) (any, error)
	isMeFn       func(id view.Identity) bool
}

func (*mockViewContext) ID() string        { return "ctx" }
func (*mockViewContext) Me() view.Identity { return view.Identity("me") }
func (m *mockViewContext) IsMe(id view.Identity) bool {
	if m.isMeFn != nil {
		return m.isMeFn(id)
	}
	return false
}
func (*mockViewContext) Initiator() view.View { return nil }
func (m *mockViewContext) GetSession(caller view.View, party view.Identity, boundToViews ...view.View) (view.Session, error) {
	if m.getSessionFn != nil {
		return m.getSessionFn(caller, party, boundToViews...)
	}
	return nil, nil
}

func (m *mockViewContext) Session() view.Session  { return m.session }
func (*mockViewContext) Context() context.Context { return context.Background() }
func (m *mockViewContext) RunView(v view.View, opts ...view.RunViewOption) (any, error) {
	if m.runViewFn != nil {
		return m.runViewFn(v, opts...)
	}
	return nil, nil
}
func (*mockViewContext) OnError(func()) {}
func (m *mockViewContext) GetService(v any) (any, error) {
	if m.getServiceFn != nil {
		return m.getServiceFn(v)
	}
	return nil, nil
}

type mockVaultProvider struct{}

func (*mockVaultProvider) Vault(string, string) (Vault, error) {
	return nil, nil
}

type mockServiceProvider struct {
	getFn func(v any) (any, error)
}

func (m *mockServiceProvider) GetService(v any) (any, error) {
	return m.getFn(v)
}

func TestGetVaultProvider(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		p := &mockServiceProvider{
			getFn: func(_ any) (any, error) {
				return &mockVaultProvider{}, nil
			},
		}
		vs, err := getVaultProvider(p)
		require.NoError(t, err)
		require.NotNil(t, vs)
	})

	t.Run("provider error", func(t *testing.T) {
		t.Parallel()
		expected := errors.New("get service failed")
		p := &mockServiceProvider{
			getFn: func(_ any) (any, error) {
				return nil, expected
			},
		}
		_, err := getVaultProvider(p)
		require.ErrorIs(t, err, expected)
	})

	t.Run("unexpected service type", func(t *testing.T) {
		t.Parallel()
		p := &mockServiceProvider{
			getFn: func(_ any) (any, error) {
				return "not a vault service", nil
			},
		}
		_, err := getVaultProvider(p)
		require.EqualError(t, err, "unexpected service type [string], want [state.VaultProvider]")
	})
}

func TestTransactionViewConstructorsAndHelpers(t *testing.T) {
	t.Parallel()

	party := view.Identity("bob")

	rv := newReceiveTransactionView()
	require.NotNil(t, rv)
	require.True(t, rv.party.IsNone())

	rvFrom := newReceiveTransactionFromView(party)
	require.NotNil(t, rvFrom)
	require.True(t, rvFrom.party.Equal(party))

	tx := &Transaction{}
	send := newSendTransactionView(tx, party)
	require.NotNil(t, send)
	require.Same(t, tx, send.tx)
	require.Equal(t, []view.Identity{party}, send.parties)

	sendBack := newSendTransactionBackView(tx)
	require.NotNil(t, sendBack)
	require.Same(t, tx, sendBack.tx)
}

func TestReceiveTransactionViews(t *testing.T) {
	t.Parallel()

	t.Run("receiveTransactionView session error payload", func(t *testing.T) {
		t.Parallel()
		ch := make(chan *view.Message, 1)
		ch <- &view.Message{Status: view.ERROR, Payload: []byte("remote error")}
		close(ch)
		ctx := &mockViewContext{session: &mockSession{recv: ch}}
		_, err := newReceiveTransactionView().Call(ctx)
		require.EqualError(t, err, "received error from remote [remote error]")
	})

	t.Run("receiveTransactionView closed channel", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{session: &mockSession{recv: newRecv()}}
		_, err := newReceiveTransactionView().Call(ctx)
		require.ErrorIs(t, err, commsession.ErrClosed)
	})

	t.Run("receiveTransactionFromView get session error", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return nil, errors.New("session error")
			},
		}
		_, err := newReceiveTransactionFromView(view.Identity("bob")).Call(ctx)
		require.EqualError(t, err, "session error")
	})

	t.Run("receiveTransactionFromView reads the party session", func(t *testing.T) {
		t.Parallel()
		ch := make(chan *view.Message, 1)
		ch <- &view.Message{Status: view.ERROR, Payload: []byte("remote error")}
		close(ch)
		var party view.Identity
		// No context session: reading it would panic.
		ctx := &mockViewContext{
			getSessionFn: func(_ view.View, p view.Identity, _ ...view.View) (view.Session, error) {
				party = p
				return &mockSession{recv: ch}, nil
			},
		}
		_, err := newReceiveTransactionFromView(view.Identity("bob")).Call(ctx)
		require.EqualError(t, err, "received error from remote [remote error]")
		require.Equal(t, view.Identity("bob"), party)
	})
}

func TestRunViewWrappers(t *testing.T) {
	t.Parallel()

	tx := &Transaction{}

	t.Run("RequestRecipientIdentity wrapper", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				return view.Identity("recipient"), nil
			},
		}
		id, err := RequestRecipientIdentity(ctx, view.Identity("other"))
		require.NoError(t, err)
		require.Equal(t, view.Identity("recipient"), id)
	})

	t.Run("ReceiveTransaction wrapper error", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				return nil, errors.New("run failed")
			},
		}
		_, err := ReceiveTransaction(ctx)
		require.EqualError(t, err, "run failed")
	})

	t.Run("ReceiveTransaction wrapper success", func(t *testing.T) {
		t.Parallel()
		expected := &Transaction{}
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				return expected, nil
			},
		}
		got, err := ReceiveTransaction(ctx)
		require.NoError(t, err)
		require.Same(t, expected, got)
	})

	t.Run("ReceiveTransaction wrappers unexpected result type", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				return 42, nil
			},
		}
		_, err := ReceiveTransaction(ctx)
		require.EqualError(t, err, "unexpected view result type [int]")
		_, err = ReceiveTransactionFrom(ctx, view.Identity("bob"))
		require.EqualError(t, err, "unexpected view result type [int]")
	})

	t.Run("ReceiveTransactionFrom wrapper error", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				return nil, errors.New("run failed")
			},
		}
		_, err := ReceiveTransactionFrom(ctx, view.Identity("bob"))
		require.EqualError(t, err, "run failed")
	})

	t.Run("ReceiveTransactionFrom wrapper success", func(t *testing.T) {
		t.Parallel()
		expected := &Transaction{}
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				return expected, nil
			},
		}
		got, err := ReceiveTransactionFrom(ctx, view.Identity("bob"))
		require.NoError(t, err)
		require.Same(t, expected, got)
	})

	t.Run("SendAndReceiveTransaction wrapper error on send", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				return nil, errors.New("send failed")
			},
		}
		_, err := SendAndReceiveTransaction(ctx, tx, view.Identity("bob"))
		require.EqualError(t, err, "send failed")
	})

	t.Run("SendAndReceiveTransaction wrapper success", func(t *testing.T) {
		t.Parallel()
		expected := &Transaction{}
		callCount := 0
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				callCount++
				if callCount == 1 {
					return nil, nil
				}
				return expected, nil
			},
		}
		got, err := SendAndReceiveTransaction(ctx, tx, view.Identity("bob"))
		require.NoError(t, err)
		require.Same(t, expected, got)
		require.Equal(t, 2, callCount)
	})

	t.Run("SendBackAndReceiveTransaction wrapper error on send", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				return nil, errors.New("send back failed")
			},
		}
		_, err := SendBackAndReceiveTransaction(ctx, tx)
		require.EqualError(t, err, "send back failed")
	})

	t.Run("SendBackAndReceiveTransaction wrapper success", func(t *testing.T) {
		t.Parallel()
		expected := &Transaction{}
		callCount := 0
		ctx := &mockViewContext{
			runViewFn: func(_ view.View, _ ...view.RunViewOption) (any, error) {
				callCount++
				if callCount == 1 {
					return nil, nil
				}
				return expected, nil
			},
		}
		got, err := SendBackAndReceiveTransaction(ctx, tx)
		require.NoError(t, err)
		require.Same(t, expected, got)
		require.Equal(t, 2, callCount)
	})
}

func TestTransactionConstructorsErrorAndWrap(t *testing.T) {
	t.Parallel()

	t.Run("wrap sets default certification", func(t *testing.T) {
		t.Parallel()
		etx := newTestEndorserTransactionWithRWSet(newTestRWSet())
		tx, err := Wrap(etx)
		require.NoError(t, err)
		require.NotNil(t, tx)
		require.NoError(t, checkChaincodeCertified(tx.Transaction))
	})

	t.Run("new transaction error paths", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			getServiceFn: func(_ any) (any, error) {
				return nil, errors.New("service missing")
			},
		}

		_, err := NewTransaction(ctx)
		require.Error(t, err)

		_, err = NewAnonymousTransaction(ctx)
		require.Error(t, err)

		_, err = NewTransactionFromBytes(ctx, []byte("raw"))
		require.Error(t, err)
	})
}

func TestSendTransactionViewCallBranches(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		tx, _, _ := newTestStateTransaction("assetns")
		ms := &mockSession{recv: make(chan *view.Message)}
		ctx := &mockViewContext{
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return ms, nil
			},
		}
		_, err := newSendTransactionView(tx, view.Identity("bob")).Call(ctx)
		require.NoError(t, err)
		require.Len(t, ms.sent, 1)
		require.Equal(t, testTxEnvelope(t), ms.sent[0])
	})

	t.Run("skip me", func(t *testing.T) {
		t.Parallel()
		tx, _, _ := newTestStateTransaction("assetns")
		ms := &mockSession{recv: make(chan *view.Message)}
		ctx := &mockViewContext{
			isMeFn: func(id view.Identity) bool {
				return id.Equal(view.Identity("me"))
			},
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return ms, nil
			},
		}
		_, err := newSendTransactionView(tx, view.Identity("me")).Call(ctx)
		require.NoError(t, err)
		require.Empty(t, ms.sent)
	})

	t.Run("bytes error", func(t *testing.T) {
		t.Parallel()
		tx, _, dtx := newTestStateTransaction("assetns")
		dtx.bytesErr = errors.New("marshal failed")
		ctx := &mockViewContext{
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return &mockSession{recv: make(chan *view.Message)}, nil
			},
		}
		_, err := newSendTransactionView(tx, view.Identity("bob")).Call(ctx)
		require.Error(t, err)
		require.ErrorContains(t, err, "failed marshalling transaction content")
	})

	t.Run("get session error", func(t *testing.T) {
		t.Parallel()
		tx, _, _ := newTestStateTransaction("assetns")
		ctx := &mockViewContext{
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return nil, errors.New("session failed")
			},
		}
		_, err := newSendTransactionView(tx, view.Identity("bob")).Call(ctx)
		require.Error(t, err)
		require.ErrorContains(t, err, "failed getting session")
	})

	t.Run("send error", func(t *testing.T) {
		t.Parallel()
		tx, _, _ := newTestStateTransaction("assetns")
		ctx := &mockViewContext{
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return &mockSession{recv: make(chan *view.Message), sendErr: errors.New("send failed")}, nil
			},
		}
		_, err := newSendTransactionView(tx, view.Identity("bob")).Call(ctx)
		require.Error(t, err)
		require.ErrorContains(t, err, "failed sending transaction content")
	})
}

func TestSendTransactionBackViewCallBranches(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		tx, _, _ := newTestStateTransaction("assetns")
		ms := &mockSession{recv: make(chan *view.Message)}
		ctx := &mockViewContext{session: ms}
		_, err := newSendTransactionBackView(tx).Call(ctx)
		require.NoError(t, err)
		require.Len(t, ms.sent, 1)
		require.Equal(t, testTxEnvelope(t), ms.sent[0])
	})

	t.Run("bytes error", func(t *testing.T) {
		t.Parallel()
		tx, _, dtx := newTestStateTransaction("assetns")
		dtx.bytesErr = errors.New("marshal failed")
		ctx := &mockViewContext{session: &mockSession{recv: make(chan *view.Message)}}
		_, err := newSendTransactionBackView(tx).Call(ctx)
		require.Error(t, err)
		require.ErrorContains(t, err, "failed marshalling transaction content")
	})

	t.Run("send error", func(t *testing.T) {
		t.Parallel()
		tx, _, _ := newTestStateTransaction("assetns")
		ctx := &mockViewContext{session: &mockSession{recv: make(chan *view.Message), sendErr: errors.New("send failed")}}
		_, err := newSendTransactionBackView(tx).Call(ctx)
		require.Error(t, err)
		require.ErrorContains(t, err, "failed sending transaction content")
	})
}

func TestRecipientViewsAndWrappers(t *testing.T) {
	t.Parallel()

	t.Run("request view get session error", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return nil, errors.New("session failed")
			},
		}
		_, err := (&requestRecipientIdentityView{Other: view.Identity("bob")}).Call(ctx)
		require.Error(t, err)
	})

	t.Run("request view send error", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return &mockSession{recv: make(chan *view.Message), sendErr: errors.New("send failed")}, nil
			},
		}
		_, err := (&requestRecipientIdentityView{Other: view.Identity("bob")}).Call(ctx)
		require.Error(t, err)
	})

	t.Run("request view invalid payload", func(t *testing.T) {
		t.Parallel()
		ch := make(chan *view.Message, 1)
		ch <- &view.Message{Status: view.OK, Payload: []byte("{bad-json")}
		close(ch)
		ctx := &mockViewContext{
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return &mockSession{recv: ch}, nil
			},
		}
		_, err := (&requestRecipientIdentityView{Other: view.Identity("bob")}).Call(ctx)
		require.Error(t, err)
	})

	t.Run("respond request view read error", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{session: &mockSession{recv: nil}}
		_, err := (&respondRequestRecipientIdentityView{}).Call(ctx)
		require.Error(t, err)
	})

	t.Run("respond request view bad payload", func(t *testing.T) {
		t.Parallel()
		ch := make(chan *view.Message, 1)
		ch <- &view.Message{Status: view.OK, Payload: []byte("{bad-json")}
		close(ch)
		ctx := &mockViewContext{session: &mockSession{recv: ch}}
		_, err := (&respondRequestRecipientIdentityView{}).Call(ctx)
		require.Error(t, err)
	})

	t.Run("exchange view get session error", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			getSessionFn: func(view.View, view.Identity, ...view.View) (view.Session, error) {
				return nil, errors.New("session failed")
			},
		}
		_, err := (&exchangeRecipientIdentitiesView{Other: view.Identity("bob")}).Call(ctx)
		require.Error(t, err)
	})

	t.Run("respond exchange view read error", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{session: &mockSession{recv: nil}}
		_, err := (&respondExchangeRecipientIdentitiesView{}).Call(ctx)
		require.Error(t, err)
	})

	t.Run("respond exchange view bad payload", func(t *testing.T) {
		t.Parallel()
		ch := make(chan *view.Message, 1)
		ch <- &view.Message{Status: view.OK, Payload: []byte("{bad-json")}
		close(ch)
		ctx := &mockViewContext{session: &mockSession{recv: ch}}
		_, err := (&respondExchangeRecipientIdentitiesView{}).Call(ctx)
		require.Error(t, err)
	})

	t.Run("respond exchange view missing recipient data", func(t *testing.T) {
		t.Parallel()
		payload, err := (&exchangeRecipientRequest{Channel: "c"}).Bytes()
		require.NoError(t, err)
		ch := make(chan *view.Message, 1)
		ch <- &view.Message{Status: view.OK, Payload: payload}
		close(ch)
		ctx := &mockViewContext{session: &mockSession{recv: ch}}
		_, err = (&respondExchangeRecipientIdentitiesView{}).Call(ctx)
		require.ErrorContains(t, err, "missing recipient data in request")
	})

	t.Run("recipient wrappers", func(t *testing.T) {
		t.Parallel()
		ctx := &mockViewContext{
			runViewFn: func(v view.View, _ ...view.RunViewOption) (any, error) {
				switch v.(type) {
				case *respondRequestRecipientIdentityView:
					return view.Identity("me"), nil
				case *exchangeRecipientIdentitiesView:
					return []view.Identity{view.Identity("me"), view.Identity("other")}, nil
				case *respondExchangeRecipientIdentitiesView:
					return []view.Identity{view.Identity("me"), view.Identity("other")}, nil
				default:
					return nil, errors.New("unexpected view")
				}
			},
		}

		id, err := RespondRequestRecipientIdentity(ctx)
		require.NoError(t, err)
		require.Equal(t, view.Identity("me"), id)

		me, other, err := ExchangeRecipientIdentities(ctx, view.Identity("other"))
		require.NoError(t, err)
		require.Equal(t, view.Identity("me"), me)
		require.Equal(t, view.Identity("other"), other)

		me, other, err = RespondExchangeRecipientIdentities(ctx)
		require.NoError(t, err)
		require.Equal(t, view.Identity("me"), me)
		require.Equal(t, view.Identity("other"), other)
	})
}

type mockNetworkForRWSetProcessor struct {
	err error
	ch  *fabric.Channel
}

func (m *mockNetworkForRWSetProcessor) Channel(string) (*fabric.Channel, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.ch, nil
}

type mockProcessTransactionForRWSetProcessor struct {
	channel string
	id      string
}

func (*mockProcessTransactionForRWSetProcessor) Network() string { return "net" }
func (m *mockProcessTransactionForRWSetProcessor) Channel() string {
	if m.channel == "" {
		return "ch"
	}
	return m.channel
}

func (m *mockProcessTransactionForRWSetProcessor) ID() string {
	if m.id == "" {
		return "tx-id"
	}
	return m.id
}

func (*mockProcessTransactionForRWSetProcessor) FunctionAndParameters() (string, []string) {
	return "fn", nil
}

type mockRequestForRWSetProcessor struct{}

func (*mockRequestForRWSetProcessor) ID() string { return "req-id" }

func TestRWSetProcessorProcessChannelError(t *testing.T) {
	t.Parallel()

	p := NewRWSetProcessor(&mockNetworkForRWSetProcessor{err: errors.New("channel failed")})
	err := p.Process(t.Context(), &mockRequestForRWSetProcessor{}, &mockProcessTransactionForRWSetProcessor{}, fabric.NewRWSet(newTestRWSet()), "assetns")
	require.Error(t, err)
	require.ErrorContains(t, err, "failed getting channel")
}

type mockDriverMetadataService struct {
	exists       bool
	transientMap driver.TransientMap
	loadErr      error
}

func (m *mockDriverMetadataService) Exists(context.Context, string) bool {
	return m.exists
}

func (*mockDriverMetadataService) StoreTransient(context.Context, string, driver.TransientMap) error {
	return nil
}

func (m *mockDriverMetadataService) LoadTransient(context.Context, string) (driver.TransientMap, error) {
	if m.loadErr != nil {
		return nil, m.loadErr
	}
	return m.transientMap, nil
}

func (*mockDriverMetadataService) PutFieldMapping(context.Context, string, string, []byte, driver.TransientMap) error {
	return nil
}

func (*mockDriverMetadataService) GetFieldMapping(context.Context, string, string, []byte) (driver.TransientMap, error) {
	return nil, nil
}

type mockDriverChannel struct {
	name       string
	metadata   driver.MetadataService
	membership driver.ChannelMembership
}

func (m *mockDriverChannel) Name() string {
	if m.name == "" {
		return "ch"
	}
	return m.name
}

func (*mockDriverChannel) Committer() driver.Committer                           { return nil }
func (*mockDriverChannel) Vault() driver.Vault                                   { return nil }
func (*mockDriverChannel) Delivery() driver.Delivery                             { return nil }
func (*mockDriverChannel) Ledger() driver.Ledger                                 { return nil }
func (*mockDriverChannel) Finality() driver.Finality                             { return nil }
func (m *mockDriverChannel) ChannelMembership() driver.ChannelMembership         { return m.membership }
func (*mockDriverChannel) ChaincodeManager() driver.ChaincodeManager             { return nil }
func (*mockDriverChannel) RWSetLoader() driver.RWSetLoader                       { return nil }
func (*mockDriverChannel) EnvelopeService() driver.EnvelopeService               { return nil }
func (*mockDriverChannel) TransactionService() driver.EndorserTransactionService { return nil }
func (m *mockDriverChannel) MetadataService() driver.MetadataService             { return m.metadata }

func (*mockDriverChannel) ChannelKey(context.Context) (*driver.ChannelKey, error) { return nil, nil }
func (*mockDriverChannel) Close() error                                           { return nil }

func TestRWSetProcessorProcessKnownTransaction(t *testing.T) { //nolint:paralleltest // swaps the package logger
	logs := recordLogs(t)
	rws := newTestRWSet()
	key, err := kvs.CreateCompositeKey("asset", []string{"1"})
	require.NoError(t, err)
	require.NoError(t, rws.SetState(t.Context(), "assetns", key, []byte("value")))

	k, err := fieldMappingKey("assetns", key)
	require.NoError(t, err)

	ms := &mockDriverMetadataService{
		exists:       true,
		transientMap: driver.TransientMap{k: []byte("secret-mapping")},
	}
	ch := fabric.NewChannel(nil, nil, &mockDriverChannel{name: "ch", metadata: ms})
	p := NewRWSetProcessor(&mockNetworkForRWSetProcessor{ch: ch})
	err = p.Process(t.Context(),
		&mockRequestForRWSetProcessor{},
		&mockProcessTransactionForRWSetProcessor{channel: "ch", id: "tx-id"},
		fabric.NewRWSet(rws),
		"assetns",
	)
	require.NoError(t, err)

	meta, err := rws.GetStateMetadata(t.Context(), "assetns", key)
	require.NoError(t, err)
	require.Equal(t, []byte("secret-mapping"), meta[k])
	require.NotContains(t, strings.Join(logs.Messages(), "\n"), "secret-mapping")
}

func TestRWSetProcessorProcessUnknownTransaction(t *testing.T) {
	t.Parallel()

	rws := newTestRWSet()
	key, err := kvs.CreateCompositeKey("asset", []string{"1"})
	require.NoError(t, err)
	require.NoError(t, rws.SetState(t.Context(), "assetns", key, []byte("value")))

	ms := &mockDriverMetadataService{exists: false}
	ch := fabric.NewChannel(nil, nil, &mockDriverChannel{name: "ch", metadata: ms})
	p := NewRWSetProcessor(&mockNetworkForRWSetProcessor{ch: ch})
	err = p.Process(t.Context(),
		&mockRequestForRWSetProcessor{},
		&mockProcessTransactionForRWSetProcessor{channel: "ch", id: "tx-id"},
		fabric.NewRWSet(rws),
		"assetns",
	)
	require.NoError(t, err)
}

var _ view.ServiceProvider = &mockServiceProvider{}

// testTxEnvelope is the envelope a sender sends for testTxRaw.
func testTxEnvelope(t *testing.T) []byte {
	t.Helper()
	env, err := fabricpb.EnvelopeFromJSONFor(testTxRaw, "fabric")
	require.NoError(t, err)
	return env
}
