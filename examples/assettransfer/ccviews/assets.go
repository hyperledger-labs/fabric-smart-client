/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ccviews

import (
	"encoding/json"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/chaincode"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// CreateAsset is the input of CreateAssetView.
type CreateAsset struct {
	AssetProperties   *AssetProperties
	PublicDescription string
}

// CreateAssetView invokes the chaincode's CreateAsset, passing the private
// properties as transient data so that only the owner's peers see them.
type CreateAssetView struct {
	*CreateAsset
}

func (c *CreateAssetView) Call(viewCtx view.Context) (any, error) {
	apRaw, err := c.AssetProperties.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "marshalling asset properties")
	}

	_, err = viewCtx.RunView(
		chaincode.NewInvokeView(
			Chaincode,
			"CreateAsset",
			c.AssetProperties.ID,
			c.PublicDescription,
		).WithTransientEntry("asset_properties", apRaw).WithEndorsersFromMyOrg().WithNumRetries(2).WithRetrySleep(2 * time.Second),
	)
	if err != nil {
		return nil, errors.Wrap(err, "creating asset")
	}
	return nil, nil
}

// CreateAssetViewFactory creates a CreateAssetView from a JSON-encoded
// CreateAsset.
type CreateAssetViewFactory struct{}

func (*CreateAssetViewFactory) NewView(in []byte) (view.View, error) {
	f := &CreateAssetView{CreateAsset: &CreateAsset{}}
	if err := json.Unmarshal(in, f.CreateAsset); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}

// ReadAsset is the input of ReadAssetView.
type ReadAsset struct {
	ID string
}

// ReadAssetView queries the chaincode for an asset's public data.
type ReadAssetView struct {
	*ReadAsset
}

func (r *ReadAssetView) Call(viewCtx view.Context) (any, error) {
	res, err := viewCtx.RunView(
		chaincode.NewQueryView(
			Chaincode, "ReadAsset", r.ID,
		).WithEndorsersFromMyOrg().WithNumRetries(2).WithRetrySleep(2 * time.Second).WithMatchEndorsementPolicy())
	if err != nil {
		return nil, errors.Wrap(err, "reading asset")
	}
	return res, nil
}

// ReadAssetViewFactory creates a ReadAssetView from a JSON-encoded ReadAsset.
type ReadAssetViewFactory struct{}

func (*ReadAssetViewFactory) NewView(in []byte) (view.View, error) {
	f := &ReadAssetView{ReadAsset: &ReadAsset{}}
	if err := json.Unmarshal(in, f.ReadAsset); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}

// ReadAssetPrivateProperties is the input of ReadAssetPrivatePropertiesView.
type ReadAssetPrivateProperties struct {
	ID string
}

// ReadAssetPrivatePropertiesView queries the peers of the caller's
// organization for an asset's private properties.
type ReadAssetPrivatePropertiesView struct {
	*ReadAssetPrivateProperties
}

func (r *ReadAssetPrivatePropertiesView) Call(viewCtx view.Context) (any, error) {
	res, err := viewCtx.RunView(chaincode.NewQueryView(Chaincode, "GetAssetPrivateProperties", r.ID).WithEndorsersFromMyOrg())
	if err != nil {
		return nil, errors.Wrap(err, "getting asset private properties")
	}
	return res, nil
}

// ReadAssetPrivatePropertiesViewFactory creates a
// ReadAssetPrivatePropertiesView from a JSON-encoded
// ReadAssetPrivateProperties.
type ReadAssetPrivatePropertiesViewFactory struct{}

func (*ReadAssetPrivatePropertiesViewFactory) NewView(in []byte) (view.View, error) {
	f := &ReadAssetPrivatePropertiesView{ReadAssetPrivateProperties: &ReadAssetPrivateProperties{}}
	if err := json.Unmarshal(in, f.ReadAssetPrivateProperties); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}

// ChangePublicDescription is the input of ChangePublicDescriptionView.
type ChangePublicDescription struct {
	ID                string
	PublicDescription string
}

// ChangePublicDescriptionView invokes the chaincode's ChangePublicDescription,
// which only the owner's organization may do.
type ChangePublicDescriptionView struct {
	*ChangePublicDescription
}

func (r *ChangePublicDescriptionView) Call(viewCtx view.Context) (any, error) {
	_, err := viewCtx.RunView(
		chaincode.NewInvokeView(
			Chaincode,
			"ChangePublicDescription",
			r.ID,
			r.PublicDescription,
		).WithEndorsersFromMyOrg(),
	)
	if err != nil {
		return nil, errors.Wrap(err, "changing public description")
	}
	return nil, nil
}

// ChangePublicDescriptionViewFactory creates a ChangePublicDescriptionView
// from a JSON-encoded ChangePublicDescription.
type ChangePublicDescriptionViewFactory struct{}

func (*ChangePublicDescriptionViewFactory) NewView(in []byte) (view.View, error) {
	f := &ChangePublicDescriptionView{ChangePublicDescription: &ChangePublicDescription{}}
	if err := json.Unmarshal(in, f.ChangePublicDescription); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}
