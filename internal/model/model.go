// Package model describes a validated request and its structured output.
package model

type Row = map[string]any

// Options holds one CLI request. Path uses dot-separated names, e.g. mail.folders.list.
type Options struct {
	Folders                                                                                                    []string
	Scope, Participant                                                                                         string
	HasAttachment, NoBody                                                                                      bool
	ScanLimit                                                                                                  int
	Path, Account, Backend                                                                                     string
	Timeout, Top                                                                                               int // seconds, number of rows
	JSON, Plain, Concise, ResultsOnly, DryRun, Force, NoWrite, NoSend, NoInput, WrapUntrusted                  bool
	Select, EnableCommandsExact                                                                                string
	Check                                                                                                      bool
	Folder, Order, Cursor, Query, Sender, Subject, After, Before                                               string
	Unread, Flagged, Read                                                                                      bool
	ID, Format, BodyFormat, Conversation, Token, Out, AttachmentID, Status, Destination, WellKnown, Name, File string
	IDs, To, CC, BCC, Attach                                                                                   []string
	Complete, Save, Review, Draft, HTML, ReplyAll                                                              bool
	Body, Comment                                                                                              string
	Set                                                                                                        map[string]bool // flags explicitly passed, keyed by long spelling without leading dashes
	ConfirmSend                                                                                                func(Row) error // call immediately before submitting. Takes the review fields.
	Accepted                                                                                                   bool            // set as soon as SMTP accepts, including partial acceptance
}
