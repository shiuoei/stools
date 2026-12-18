//go:build !windows || !amd64

package ocr

import "context"

const Available = false

func Inspect(context.Context) ComponentState { return Missing }

type Client struct{}

func (*Client) Close()                                              {}
func (*Client) Run(context.Context, string, []byte) ([]Line, error) { return nil, ErrMissing }
func HandleWorker()                                                 {}
func Install(context.Context) error                                 { return ErrMissing }
