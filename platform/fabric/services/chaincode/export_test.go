/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode

// The accessors let the external tests read what the constructors and With*
// methods set.

func (v *EndorseView) InvokeCall() *invokeCall { return &v.invokeCall }

func (i *InvokeView) InvokeCall() *invokeCall { return &i.invokeCall }

func (v *QueryView) InvokeCall() *invokeCall { return &v.invokeCall }
