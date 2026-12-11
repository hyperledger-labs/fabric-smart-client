/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fake

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type RWSet struct {
	driver.RWSet
	NamespacesList []vstore.Namespace
	DoneCalls      int
}

func (r *RWSet) Namespaces() []vstore.Namespace {
	return append([]vstore.Namespace(nil), r.NamespacesList...)
}

func (r *RWSet) Done() {
	r.DoneCalls++
}

type ProcessTransaction struct {
	IDValue      string
	NetworkValue string
	ChannelValue string
	Function     string
	Args         []string
}

func (p *ProcessTransaction) Network() string {
	return p.NetworkValue
}

func (p *ProcessTransaction) Channel() string {
	return p.ChannelValue
}

func (p *ProcessTransaction) ID() string {
	return p.IDValue
}

func (p *ProcessTransaction) FunctionAndParameters() (string, []string) {
	return p.Function, append([]string(nil), p.Args...)
}

type Transaction struct {
	driver.Transaction
	RWSetValue driver.RWSet
	RWSetErr   error
}

func (t *Transaction) GetRWSet(context.Context) (driver.RWSet, error) {
	return t.RWSetValue, t.RWSetErr
}

type SignerSerializer struct {
	Serialized   []byte
	SerializeErr error
	Signature    []byte
	SignErr      error
}

func (s *SignerSerializer) Serialize() ([]byte, error) {
	return s.Serialized, s.SerializeErr
}

func (s *SignerSerializer) Sign([]byte) ([]byte, error) {
	return s.Signature, s.SignErr
}

type EnvelopeService struct {
	driver.EnvelopeService
	ExistsValue bool
	Envelope    []byte
	LoadErr     error
}

func (e *EnvelopeService) Exists(context.Context, string) (bool, error) {
	return e.ExistsValue, nil
}

func (e *EnvelopeService) LoadEnvelope(context.Context, string) ([]byte, error) {
	return e.Envelope, e.LoadErr
}

type EndorserTransactionService struct {
	driver.EndorserTransactionService
	ExistsValue bool
	Transaction []byte
	LoadErr     error
}

func (e *EndorserTransactionService) Exists(context.Context, string) bool {
	return e.ExistsValue
}

func (e *EndorserTransactionService) LoadTransaction(context.Context, string) ([]byte, error) {
	return e.Transaction, e.LoadErr
}

type Channel struct {
	driver.Channel
	EnvelopeServiceValue    driver.EnvelopeService
	TransactionServiceValue driver.EndorserTransactionService
	RWSetLoaderValue        driver.RWSetLoader
}

func (c *Channel) EnvelopeService() driver.EnvelopeService {
	return c.EnvelopeServiceValue
}

func (c *Channel) TransactionService() driver.EndorserTransactionService {
	return c.TransactionServiceValue
}

func (c *Channel) RWSetLoader() driver.RWSetLoader {
	return c.RWSetLoaderValue
}

type ChannelProvider struct {
	ChannelValue driver.Channel
	ChannelErr   error
}

func (c *ChannelProvider) Channel(string) (driver.Channel, error) {
	return c.ChannelValue, c.ChannelErr
}
