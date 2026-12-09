/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package delivery

import (
	"context"
	"crypto/tls"
	"math"
	"slices"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	ab "github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/committer"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/fabricutils"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/services"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/proto"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	viewgrpc "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// TxEvent reports the outcome of waiting for a single transaction to be
// committed. Committed distinguishes a successful commit from a failure
// described by Err; Block and IndexInBlock locate the transaction in the
// ledger, and CommitPeer names the peer that reported it.
type TxEvent struct {
	TxID         string
	Committed    bool
	Block        uint64
	IndexInBlock int
	CommitPeer   string
	Err          error
}

// DeliverStream defines the interface that abstracts deliver grpc calls to peer
type DeliverStream interface {
	Send(*common.Envelope) error
	Recv() (*pb.DeliverResponse, error)
	CloseSend() error
}

// DeliverFiltered is DeliverStream's filtered-block variant: same three-method
// shape, kept as a distinct name to say which kind of stream a value is.
type DeliverFiltered = DeliverStream

// DeliverClient defines the interface to create a DeliverStream client
type DeliverClient interface {
	// NewDeliverFiltered returns a DeliverFiltered
	NewDeliverFiltered(ctx context.Context, opts ...grpc.CallOption) (DeliverFiltered, error)

	// NewDeliver returns a DeliverStream
	NewDeliver(ctx context.Context, opts ...grpc.CallOption) (DeliverStream, error)

	// Certificate returns tls certificate for the deliver client to peer
	Certificate() *tls.Certificate
}

// deliverClient implements DeliverClient interface
type deliverClient struct {
	client services.PeerClient
}

// NewDeliverClient returns a DeliverClient backed by the given peer client. The
// error is always nil today; connecting to the peer is deferred to NewDeliver
// and NewDeliverFiltered.
func NewDeliverClient(client services.PeerClient) (DeliverClient, error) {
	return &deliverClient{
		client: client,
	}, nil
}

// NewDeliver creates a DeliverStream client
func (d *deliverClient) NewDeliver(ctx context.Context, opts ...grpc.CallOption) (DeliverStream, error) {
	dc, err := d.client.DeliverClient(ctx)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to create deliver client for peer %s", d.client.Address())
	}
	df, err := dc.Deliver(ctx, opts...)
	if err != nil {
		rpcStatus, _ := status.FromError(err)
		return nil, errors.Wrapf(err, "failed to new a deliver filtered, rpcStatus=%+v", rpcStatus)
	}
	return df, nil
}

// NewDeliverFiltered creates a DeliverFiltered client
func (d *deliverClient) NewDeliverFiltered(ctx context.Context, opts ...grpc.CallOption) (DeliverFiltered, error) {
	dc, err := d.client.DeliverClient(ctx)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to create deliver client for peer %s", d.client.Address())
	}
	df, err := dc.DeliverFiltered(ctx, opts...)
	if err != nil {
		rpcStatus, _ := status.FromError(err)
		return nil, errors.Wrapf(err, "failed to new a deliver filtered, rpcStatus=%+v", rpcStatus)
	}
	return df, nil
}

// Certificate returns the TLS certificate the underlying peer client presents.
// The returned pointer refers to a copy, so mutating it does not affect the
// client.
func (d *deliverClient) Certificate() *tls.Certificate {
	cert := d.client.Certificate()
	return &cert
}

// CreateDeliverEnvelope creates the signed seek envelope that opens a Deliver
// stream. It requests every block from start onwards with no upper bound, and
// asks the peer to block until each next block is ready rather than ending the
// stream at the current ledger height. If cert is non-nil its SHA2-256 hash is
// bound into the envelope, as the peer requires when client TLS auth is
// enabled.
func CreateDeliverEnvelope(channelID string, signingIdentity driver.SigningIdentity, cert *tls.Certificate, start *ab.SeekPosition) (*common.Envelope, error) {
	logger.Debugf("create delivery envelope starting from: [%s]", start)
	creator, err := signingIdentity.Serialize()
	if err != nil {
		return nil, err
	}

	// check for client certificate and compute SHA2-256 on certificate if present
	tlsCertHash, err := viewgrpc.GetTLSCertHash(cert)
	if err != nil {
		return nil, err
	}

	_, header, err := CreateHeader(common.HeaderType_DELIVER_SEEK_INFO, channelID, creator, tlsCertHash)
	if err != nil {
		return nil, err
	}

	stop := &ab.SeekPosition{
		Type: &ab.SeekPosition_Specified{
			Specified: &ab.SeekSpecified{
				Number: math.MaxUint64,
			},
		},
	}

	seekInfo := &ab.SeekInfo{
		Start:    start,
		Stop:     stop,
		Behavior: ab.SeekInfo_BLOCK_UNTIL_READY,
	}

	raw, err := proto.Marshal(seekInfo)
	if err != nil {
		return nil, errors.Wrap(err, "error marshaling SeekInfo")
	}

	envelope, err := CreateEnvelope(raw, header, signingIdentity)
	if err != nil {
		return nil, err
	}

	return envelope, nil
}

// DeliverSend sends the seek envelope on the stream and then half-closes it,
// since a Deliver client only ever sends this one message. It returns the error
// from the send; a failure to close is logged rather than returned, because the
// stream is still usable for receiving.
func DeliverSend(df DeliverStream, envelope *common.Envelope) error {
	err := df.Send(envelope)
	if err := df.CloseSend(); err != nil {
		logger.Warnf("error closing deliver stream: %s", err)
	}
	return err
}

// DeliverReceive reads from a filtered Deliver stream until it sees the
// transaction txid, then reports the outcome on eventCh exactly once and
// returns. An invalid transaction produces an event with Err set by
// invalidTxError. A stream error, or a status response other than a block, also
// produces an event with Err set.
//
// A block can carry several envelopes with txid. The outcome is that of the
// valid endorser transaction if the block has one, and otherwise that of the
// first envelope, as committer.ShadowedEnvelopes describes, so an invalid
// envelope forged with txid cannot hide the honest one.
func DeliverReceive(df DeliverFiltered, address, txid string, eventCh chan<- TxEvent) error {
	event := TxEvent{
		TxID:       txid,
		Committed:  false,
		CommitPeer: address,
	}

read:
	for {
		resp, err := df.Recv()
		if err != nil {
			event.Err = errors.WithMessagef(err, "error receiving deliver response from peer %s", address)
			break read
		}
		switch r := resp.Type.(type) {
		case *pb.DeliverResponse_FilteredBlock:
			filteredTransactions := r.FilteredBlock.FilteredTransactions
			for i, tx := range filteredTransactions {
				logger.Debugf("transaction [%s] in block [%d]", tx.Txid, r.FilteredBlock.Number)
				if tx.Txid == txid {
					if tx.TxValidationCode != pb.TxValidationCode_VALID {
						// A valid envelope with the same txID later in the block shadows this one.
						if j := slices.IndexFunc(filteredTransactions[i+1:], func(o *pb.FilteredTransaction) bool {
							return o.Txid == txid && o.Type == common.HeaderType_ENDORSER_TRANSACTION && o.TxValidationCode == pb.TxValidationCode_VALID
						}); j >= 0 {
							i += 1 + j
							tx = filteredTransactions[i]
						}
					}
					if tx.TxValidationCode == pb.TxValidationCode_VALID {
						logger.Debugf("transaction [%s] in block [%d] is valid", tx.Txid, r.FilteredBlock.Number)
						event.Committed = true
						event.Block = r.FilteredBlock.Number
						event.IndexInBlock = i
					} else {
						logger.Debugf("transaction [%s] in block [%d] is not valid [%s]", tx.Txid, r.FilteredBlock.Number, tx.TxValidationCode)
						event.Err = invalidTxError(tx.Txid, tx.TxValidationCode)
					}
					break read
				}
			}
		case *pb.DeliverResponse_Block:
			if r.Block == nil || r.Block.Data == nil || r.Block.Header == nil {
				event.Err = errors.Errorf("received malformed block from peer %s", address)
				break read
			}
			// Computed only when txid matches an invalid envelope.
			var shadowed []bool
			for i, tx := range r.Block.Data.Data {
				_, _, chdr, err := fabricutils.UnmarshalTx(tx)
				if err != nil {
					event.Err = errors.Wrapf(err, "error parsing transaction [%d,%d]", r.Block.Header.Number, i)
					break read
				} else if chdr.TxId == txid {
					// A full block carries its verdicts in TRANSACTIONS_FILTER metadata
					// rather than inline, so matching the transaction ID only proves the
					// transaction was included in the block - Fabric includes rejected
					// transactions too. Read the verdict before reporting it committed,
					// matching the FilteredBlock branch above.
					code, err := validationCodeAt(r.Block, i)
					if err != nil {
						event.Err = err
						break read
					}
					if pb.TxValidationCode(code) != pb.TxValidationCode_VALID {
						if shadowed == nil {
							shadowed = committer.ShadowedEnvelopes(r.Block)
						}
						if shadowed != nil && shadowed[i] {
							// A valid envelope with the same txID later in the block shadows this one.
							continue
						}
						logger.Debugf("transaction [%s] in block [%d] is not valid [%s]", txid, r.Block.Header.Number, pb.TxValidationCode(code))
						event.Err = invalidTxError(txid, pb.TxValidationCode(code))
						break read
					}
					event.Committed = true
					event.Block = r.Block.Header.Number
					event.IndexInBlock = i
					break read
				}
			}
		case *pb.DeliverResponse_Status:
			event.Err = errors.Errorf("deliver completed with status (%s) before txid %s received from peer %s", r.Status, txid, address)
			break read
		default:
			event.Err = errors.Errorf("received unexpected response type (%T) from peer %s", r, address)
			break read
		}
	}

	select {
	case eventCh <- event:
	default:
	}

	return event.Err
}

// invalidTxError is the error of transaction txID found invalid with code. It
// wraps driver.ErrTransactionInvalid unless code is DUPLICATE_TXID: the stream
// starts at the newest block, so the envelope it found may be a copy of txID
// that a block before it already committed as valid.
func invalidTxError(txID string, code pb.TxValidationCode) error {
	if code == pb.TxValidationCode_DUPLICATE_TXID {
		return errors.Errorf("transaction [%s] status is not valid: %s", txID, code)
	}
	return errors.Wrapf(driver.ErrTransactionInvalid, "transaction [%s] status is not valid: %s", txID, code)
}

// DeliverWaitForResponse waits for either eventChan has value (i.e., response has been received) or ctx is timed out
// This function assumes that the eventCh is only for the specified txid
// If an eventCh is shared by multiple transactions, a loop should be used to listen to events from multiple transactions
func DeliverWaitForResponse(ctx context.Context, eventCh <-chan TxEvent, txid string) (bool, uint64, int, error) {
	select {
	case event := <-eventCh:
		if txid == event.TxID {
			return event.Committed, event.Block, event.IndexInBlock, event.Err
		}
		// should never get here
		return false, 0, 0, errors.Errorf("no event received for txid %s", txid)
	case <-ctx.Done():
		return false, 0, 0, errors.Errorf("timed out waiting for committing txid [%s]", txid)
	}
}

// CreateHeader creates the common.Header for a transaction of the given type,
// returning the freshly generated transaction ID alongside it. tlsCertHash
// binds the client TLS certificate into the header and is only applicable when
// the peer has ClientAuthRequired set.
func CreateHeader(txType common.HeaderType, channelID string, creator, tlsCertHash []byte) (string, *common.Header, error) {
	ts := timestamppb.Now()

	nonce, err := GetRandomNonce()
	if err != nil {
		return "", nil, err
	}

	txID := protoutil.ComputeTxID(nonce, creator)

	chdr := &common.ChannelHeader{
		Type:        int32(txType),
		ChannelId:   channelID,
		TxId:        txID,
		Epoch:       0,
		Timestamp:   ts,
		TlsCertHash: tlsCertHash,
	}
	chdrBytes, err := proto.Marshal(chdr)
	if err != nil {
		return "", nil, err
	}

	shdr := &common.SignatureHeader{
		Creator: creator,
		Nonce:   nonce,
	}
	shdrBytes, err := proto.Marshal(shdr)
	if err != nil {
		return "", nil, err
	}

	header := &common.Header{
		ChannelHeader:   chdrBytes,
		SignatureHeader: shdrBytes,
	}

	return txID, header, nil
}

// CreateEnvelope creates a common.Envelope with given tx bytes, header, and SigningIdentity
func CreateEnvelope(data []byte, header *common.Header, signingIdentity driver.SigningIdentity) (*common.Envelope, error) {
	payload := &common.Payload{
		Header: header,
		Data:   data,
	}

	payloadBytes, err := proto.Marshal(payload)
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal common.Payload")
	}

	signature, err := signingIdentity.Sign(payloadBytes)
	if err != nil {
		return nil, err
	}

	txEnvelope := &common.Envelope{
		Payload:   payloadBytes,
		Signature: signature,
	}

	return txEnvelope, nil
}
