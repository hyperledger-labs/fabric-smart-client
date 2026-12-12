/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ledger

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

const (
	QuerySystemChaincode = "qscc"

	GetChainInfo       string = "GetChainInfo"
	GetBlockByNumber   string = "GetBlockByNumber"
	GetTransactionByID string = "GetTransactionByID"
	GetBlockByTxID     string = "GetBlockByTxID"
)

type Ledger struct {
	ChannelName        string
	ChaincodeManager   driver.ChaincodeManager
	LocalMembership    driver.LocalMembership
	ConfigService      config.Network
	TransactionManager driver.TransactionManager
}

func New(
	channelName string,
	chaincodeManager driver.ChaincodeManager,
	localMembership driver.LocalMembership,
	configService config.Network,
	transactionManager driver.TransactionManager,
) *Ledger {
	return &Ledger{
		ChannelName:        channelName,
		ChaincodeManager:   chaincodeManager,
		LocalMembership:    localMembership,
		ConfigService:      configService,
		TransactionManager: transactionManager,
	}
}

func (l *Ledger) GetLedgerInfo(ctx context.Context) (*driver.LedgerInfo, error) {
	raw, err := l.queryChaincode(ctx, GetChainInfo, nil)
	if err != nil {
		return nil, errors.Wrap(err, "failed querying chain info")
	}
	bi := &cb.BlockchainInfo{}
	if err := proto.Unmarshal(raw, bi); err != nil {
		return nil, errors.Wrap(err, "failed unmarshalling block info")
	}
	return &driver.LedgerInfo{
		Height:            bi.Height,
		CurrentBlockHash:  bi.CurrentBlockHash,
		PreviousBlockHash: bi.PreviousBlockHash,
	}, nil
}

// GetTransactionByID returns the transaction with the given txID and its
// validation code. qscc returns the first envelope carrying txID, which can be
// an invalid envelope forged with the txID and ordered ahead of the honest one
// in the same block. When that envelope is invalid, GetTransactionByID returns
// the valid endorser transaction with the same txID in its block, if there is
// one (see committer.ShadowedEnvelopes), and otherwise the envelope qscc
// returned. It asks the same peer for the block, and returns an error, not the
// invalid envelope, when it cannot read the block.
func (l *Ledger) GetTransactionByID(ctx context.Context, txID string) (driver.ProcessedTransaction, error) {
	peerConnConf, err := l.pickQueryPeer()
	if err != nil {
		return nil, err
	}
	raw, err := l.queryPeer(ctx, peerConnConf, GetTransactionByID, txID)
	if err != nil {
		return nil, err
	}
	// NewProcessedTransaction rejects an envelope that is not an endorser
	// transaction, which an invalid forgery can be; its error is returned
	// only if no valid envelope shadows it.
	pt, ptErr := l.TransactionManager.NewProcessedTransaction(raw)
	if ptErr == nil && pt.IsValid() {
		return pt, nil
	}
	if ptErr != nil {
		code := &pb.ProcessedTransaction{}
		if err := proto.Unmarshal(raw, code); err != nil || code.GetValidationCode() == int32(pb.TxValidationCode_VALID) {
			return nil, ptErr
		}
	}
	shadowing, err := l.shadowingTransaction(ctx, peerConnConf, txID)
	if err != nil {
		return nil, err
	}
	if shadowing != nil {
		return shadowing, nil
	}
	return pt, ptErr
}

// shadowingTransaction returns the valid endorser transaction carrying txID in
// the block the peer holds for txID, or nil if the block has none. This is the
// rule of committer.ShadowedEnvelopes: only a valid endorser transaction
// shadows. Only that block needs checking: Fabric flags an envelope carrying
// txID in a later block DUPLICATE_TXID.
func (l *Ledger) shadowingTransaction(ctx context.Context, peerConnConf *grpcconn.ConnectionConfig, txID string) (driver.ProcessedTransaction, error) {
	raw, err := l.queryPeer(ctx, peerConnConf, GetBlockByTxID, txID)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed fetching block of transaction [%s]", txID)
	}
	block := &cb.Block{}
	if err := proto.Unmarshal(raw, block); err != nil {
		return nil, errors.Wrapf(err, "failed unmarshalling block of transaction [%s]", txID)
	}
	var flags []byte
	if metadata := block.GetMetadata().GetMetadata(); len(metadata) > int(cb.BlockMetadataIndex_TRANSACTIONS_FILTER) {
		flags = metadata[cb.BlockMetadataIndex_TRANSACTIONS_FILTER]
	}
	for i, tx := range block.GetData().GetData() {
		if i >= len(flags) || pb.TxValidationCode(flags[i]) != pb.TxValidationCode_VALID {
			continue
		}
		_, _, chdr, err := protoutil.UnmarshalTx(tx)
		if err != nil || chdr.GetTxId() != txID || cb.HeaderType(chdr.GetType()) != cb.HeaderType_ENDORSER_TRANSACTION {
			continue
		}
		return (&Block{Block: block, TransactionManager: l.TransactionManager}).ProcessedTransaction(i)
	}
	return nil, nil
}

func (l *Ledger) GetBlockNumberByTxID(ctx context.Context, txID string) (uint64, error) {
	raw, err := l.queryChaincode(ctx, GetBlockByTxID, txID)
	if err != nil {
		return 0, err
	}
	block := &cb.Block{}
	if err := proto.Unmarshal(raw, block); err != nil {
		return 0, errors.Wrap(err, "unmarshal failed")
	}
	// A block that unmarshals successfully can still carry no Header, since
	// an absent optional message is a valid encoding. The bytes come from a
	// remote peer, so treat a missing header as a query failure rather than
	// dereferencing block.Header directly.
	header := block.GetHeader()
	if header == nil {
		return 0, errors.Errorf("block for txID [%s] has no header", txID)
	}
	return header.Number, nil
}

// GetBlockByNumber fetches a block by number
func (l *Ledger) GetBlockByNumber(ctx context.Context, number uint64) (driver.Block, error) {
	raw, err := l.queryChaincode(ctx, GetBlockByNumber, number)
	if err != nil {
		return nil, err
	}
	block := &cb.Block{}
	if err := proto.Unmarshal(raw, block); err != nil {
		return nil, errors.Wrap(err, "unmarshal failed")
	}
	return &Block{Block: block, TransactionManager: l.TransactionManager}, nil
}

func (l *Ledger) queryChaincode(ctx context.Context, function string, param any) ([]byte, error) {
	peerConnConf, err := l.pickQueryPeer()
	if err != nil {
		return nil, err
	}
	return l.queryPeer(ctx, peerConnConf, function, param)
}

func (l *Ledger) pickQueryPeer() (*grpcconn.ConnectionConfig, error) {
	peerConnConf := l.ConfigService.PickPeer(config.PeerForQuery)
	if peerConnConf == nil {
		return nil, errors.New("no peer configured for query")
	}
	return peerConnConf, nil
}

// queryPeer runs function of the query system chaincode on the peer of
// peerConnConf under ctx.
func (l *Ledger) queryPeer(ctx context.Context, peerConnConf *grpcconn.ConnectionConfig, function string, param any) ([]byte, error) {
	params := []any{l.ChannelName}
	if param != nil {
		params = append(params, param)
	}
	return l.ChaincodeManager.Chaincode(QuerySystemChaincode).
		NewInvocation(function, params...).
		WithSignerIdentity(l.LocalMembership.DefaultIdentity()).
		WithEndorsersByConnConfig(peerConnConf).
		Query(ctx)
}

// Block wraps a Fabric block
type Block struct {
	*cb.Block
	TransactionManager driver.TransactionManager
}

// DataAt returns the data stored at the passed index. block.Data is
// populated by whoever produced the block, so a malformed or malicious
// block (e.g. fetched via GetBlockByNumber from a remote peer) can have a
// nil Data or a Data.Data shorter than the caller expects, which would
// otherwise panic on a bare slice index.
func (b *Block) DataAt(i int) []byte {
	if b.Data == nil || i < 0 || i >= len(b.Data.Data) {
		return nil
	}
	return b.Data.Data[i]
}

// ProcessedTransaction returns the ProcessedTransaction at passed index
func (b *Block) ProcessedTransaction(i int) (driver.ProcessedTransaction, error) {
	if b.Data == nil || i < 0 || i >= len(b.Data.Data) {
		return nil, errors.Errorf("transaction index [%d] out of range [0,%d)", i, len(b.Data.GetData()))
	}
	if b.Metadata == nil || int(cb.BlockMetadataIndex_TRANSACTIONS_FILTER) >= len(b.Metadata.Metadata) {
		return nil, errors.New("block metadata missing transactions filter entry")
	}
	txFilter := b.Metadata.Metadata[cb.BlockMetadataIndex_TRANSACTIONS_FILTER]
	if i >= len(txFilter) {
		return nil, errors.Errorf("transactions filter index [%d] out of range [0,%d)", i, len(txFilter))
	}

	env := &cb.Envelope{}
	if err := proto.Unmarshal(b.Data.Data[i], env); err != nil {
		return nil, err
	}
	pt := &pb.ProcessedTransaction{
		TransactionEnvelope: env,
		ValidationCode:      int32(txFilter[i]),
	}
	ptRaw, err := proto.Marshal(pt)
	if err != nil {
		return nil, errors.Wrap(err, "marshal failed")
	}
	return b.TransactionManager.NewProcessedTransaction(ptRaw)
}
