/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package committer

import (
	"context"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	cdriver "github.com/hyperledger-labs/fabric-smart-client/platform/common/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type ValidationFlags []uint8

func (c *Committer) HandleEndorserTransaction(ctx context.Context, block *common.BlockMetadata, tx CommitTx) (*FinalityEvent, error) {
	logger.DebugfContext(ctx, "[%s] EndorserClient transaction received: %s", c.ChannelConfig.ID(), tx.TxID)
	fabricValidationCode, event, err := MapFinalityEvent(ctx, block, tx.TxNum, tx.TxID)
	if err != nil {
		return nil, err
	}

	if pb.TxValidationCode(fabricValidationCode) == pb.TxValidationCode_VALID {
		alreadyValid, err := c.CommitEndorserTransaction(ctx, event.TxID, tx.BlkNum, tx.TxNum, tx.Envelope, event)
		if err == nil {
			if !alreadyValid {
				if err := c.GetChaincodeEvents(tx.Envelope, tx.BlkNum); err != nil {
					return nil, errors.Wrapf(err, "failed to publish chaincode events [%s]", event.TxID)
				}
			}
			c.logger.DebugfContext(ctx, "Processed transaction")
			return event, nil
		}
		if !errors.HasCause(err, ErrDiscardTX) {
			return nil, errors.Wrapf(err, "failed committing transaction [%s]", event.TxID)
		}
		// in this case, we will discard the transaction
		event.ValidationCode = convertValidationCode(int32(pb.TxValidationCode_INVALID_OTHER_REASON))
		event.ValidationMessage = err.Error()
	}

	if err := c.DiscardEndorserTransaction(ctx, event.TxID, tx.BlkNum, tx.Raw, event); err != nil {
		return nil, errors.Wrapf(err, "failed discarding transaction [%s]", event.TxID)
	}
	c.logger.DebugfContext(ctx, "Discarded transaction")
	return event, nil
}

func MapFinalityEvent(ctx context.Context, block *common.BlockMetadata, txNum driver.TxNum, txID string) (uint8, *FinalityEvent, error) {
	if len(block.Metadata) <= int(common.BlockMetadataIndex_TRANSACTIONS_FILTER) {
		return 0, nil, errors.New("block metadata lacks transaction filter")
	}

	validationFlags := ValidationFlags(block.Metadata[common.BlockMetadataIndex_TRANSACTIONS_FILTER])
	if txNum >= uint64(len(validationFlags)) {
		return 0, nil, errors.Errorf("transaction number [%d] out of range for validation flags of length [%d]", txNum, len(validationFlags))
	}

	fabricValidationCode := validationFlags[txNum]
	validationCode, validationMessage := MapValidationCode(int32(fabricValidationCode))
	event := &FinalityEvent{
		Ctx:               ctx,
		TxID:              txID,
		ValidationCode:    validationCode,
		ValidationMessage: validationMessage,
	}
	return fabricValidationCode, event, nil
}

func MapValidationCode(code int32) (int, string) {
	return convertValidationCode(code), pb.TxValidationCode_name[code]
}

// GetChaincodeEvents reads the chaincode events and notifies the listeners registered to the specific chaincode.
func (c *Committer) GetChaincodeEvents(env *common.Envelope, blockNum cdriver.BlockNum) error {
	chaincodeEvent, err := readChaincodeEvent(env, blockNum)
	if err != nil {
		return errors.Wrap(err, "error reading chaincode event")
	}
	if chaincodeEvent != nil {
		logger.Debugf("Chaincode Event Received: ", chaincodeEvent)
		c.notifyChaincodeListeners(chaincodeEvent)
	}
	return nil
}

// CommitEndorserTransaction commits a transaction that Fabric found valid to the
// vault. It returns true if the vault already holds it as Valid, and false
// otherwise, after committing the transaction or skipping one this node does not
// track. It also returns false when another replica sharing the vault commits
// the transaction during this call. Either way, a read-write set the vault holds
// for a Valid transaction is released.
//
// A transaction the vault holds as Invalid is committed from the block envelope.
// Fabric marks a transaction ID as DUPLICATE_TXID once it is in the ledger or a
// valid envelope earlier in the block carries it, so a valid flag for a
// transaction this node holds as Invalid means the node discarded it locally.
// Fabric's verdict overrides that discard. An invalid envelope with the same
// txID earlier in the block does not cause it: [Committer.Commit] skips that
// envelope. The commit follows the Busy path: when this node holds
// the transaction only as a stored envelope, the ordered read-write set is
// matched against it, so a transaction discarded because the sets differ fails
// with [ErrDiscardTX] again and stays Invalid. Like a Busy transaction, it is
// committed without the namespace and transaction filters applied to
// transactions this node does not track.
func (c *Committer) CommitEndorserTransaction(ctx context.Context, txID string, blockNum cdriver.BlockNum, indexInBlock uint64, env *common.Envelope, event *FinalityEvent) (bool, error) {
	logger.DebugfContext(ctx, "transaction [%s] in block [%d] is valid for fabric, commit!", txID, blockNum)

	event.Block = blockNum
	event.IndexInBlock = indexInBlock

	vc, _, err := c.Status(ctx, txID)
	if err != nil {
		return false, errors.Wrapf(err, "failed getting tx's status [%s]", txID)
	}

	switch vc {
	case driver.Valid:
		logger.Debugf("transaction [%s] in block [%d] is already marked as valid, skipping", txID, blockNum)
		c.releaseRWSet(ctx, txID, blockNum, indexInBlock)
		return true, nil
	case driver.Invalid:
		logger.Debugf("transaction [%s] in block [%d] is marked as invalid locally, committing it as fabric found it valid", txID, blockNum)
		if err := c.commitBusyTx(ctx, txID, blockNum, indexInBlock, env); err != nil {
			return false, errors.Wrapf(err, "failed committing locally discarded transaction [%s]", txID)
		}
		return false, nil
	}

	if err := c.CommitTX(ctx, event.TxID, event.Block, event.IndexInBlock, env); err != nil {
		return false, errors.Wrapf(err, "failed committing transaction [%s]", txID)
	}
	return false, nil
}

// DiscardEndorserTransaction marks a transaction as Invalid in the vault, because
// Fabric found it invalid or its commit failed with [ErrDiscardTX]. It sets
// event.Err, wrapping [driver.ErrTransactionInvalid], so a caller waiting on the
// finality event sees the failure, unless
// the vault already holds the transaction as Valid. A transient vault failure is
// returned so the block is retried; any other discard failure is logged, because
// it would recur on every retry and stop the channel.
//
// The envelope is neither stored nor read. Anyone who knows a txID can have an
// envelope carrying it ordered: Fabric flags it invalid, for instance
// BAD_PROPOSAL_TXID when the txID is not derived from its creator, but does not
// count it as the first occurrence of the txID, so the honest envelope later in
// the same block is still VALID. A stored invalid envelope would be the one the
// honest envelope is matched against, and the honest transaction would be
// discarded. The envelope argument is unused.
func (c *Committer) DiscardEndorserTransaction(ctx context.Context, txID string, blockNum cdriver.BlockNum, _ []byte, event *FinalityEvent) error {
	logger.DebugfContext(ctx, "transaction [%s] in block [%d] is not valid for fabric [%s], discard!", txID, blockNum, event.ValidationCode)

	vc, _, err := c.Status(ctx, txID)
	if err != nil {
		return errors.Wrapf(err, "failed getting tx's status [%s]", txID)
	}
	if vc == driver.Valid {
		// Fabric flags a later envelope with the txID of a valid transaction
		// DUPLICATE_TXID. The transaction stays Valid. Anyone can have such an
		// envelope ordered, once per copy, so the line is Debug.
		logger.Debugf("transaction [%s] in block [%d] is marked as valid but for fabric is invalid", txID, blockNum)
		return nil
	}

	event.Err = errors.Wrapf(driver.ErrTransactionInvalid, "transaction [%s] status is not valid [%d], message [%s]", txID, event.ValidationCode, event.ValidationMessage)
	if err := c.DiscardTx(ctx, event.TxID, event.ValidationMessage); err != nil {
		// A transient failure is returned so the block is retried. Any other
		// failure would recur on every retry and stop the channel, so it is
		// only logged.
		if classify(err) == classRetry {
			return errors.WithMessagef(err, "failed discarding tx [%s] in state db", txID)
		}
		c.logger.Errorf("failed discarding tx [%s] in state db: %s", txID, err)
	}
	return nil
}

func convertValidationCode(vc int32) driver.ValidationCode {
	switch pb.TxValidationCode(vc) {
	case pb.TxValidationCode_VALID:
		return driver.Valid
	default:
		return driver.Invalid
	}
}
