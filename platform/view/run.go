/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

// RunCall runs the view call v in viewCtx; it is a shortcut for
// viewCtx.RunView(nil, WithViewCall(v)).
func RunCall(viewCtx Context, v func(viewCtx Context) (any, error)) (any, error) {
	return viewCtx.RunView(nil, WithViewCall(v))
}

// AsResponderCall runs the view call v as a responder of session. An initiator uses it to behave
// temporarily as a responder, which is a view whose context has a default session
// (viewCtx.Session()) that an initiator established.
func AsResponderCall(viewCtx Context, session Session, v func(viewCtx Context) (any, error)) (any, error) {
	return viewCtx.RunView(nil, WithViewCall(v), AsResponder(session))
}

// AsInitiatorCall runs the view call v with initiator as viewCtx.Initiator(). A responder uses it
// to behave temporarily as an initiator, which is a view whose context has an initiator.
func AsInitiatorCall(viewCtx Context, initiator View, v func(viewCtx Context) (any, error)) (any, error) {
	return viewCtx.RunView(initiator, WithViewCall(v), AsInitiator())
}

// AsInitiatorView runs initiator with itself as viewCtx.Initiator(). A responder uses it to
// behave temporarily as an initiator.
func AsInitiatorView(viewCtx Context, initiator View) (any, error) {
	return viewCtx.RunView(initiator, AsInitiator())
}
