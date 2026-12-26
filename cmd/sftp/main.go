// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

// panel-sftp serves files over standard input and output. The panel starts it
// inside a website's container, as the customer, so it sees nothing else.
package main

import (
	"io"
	"log"
	"os"

	"github.com/pkg/sftp"
)

type stdio struct {
	io.Reader
	io.WriteCloser
}

func main() {
	s, err := sftp.NewServer(stdio{os.Stdin, os.Stdout}, sftp.WithServerWorkingDirectory("/site"))
	if err != nil {
		log.Fatal(err)
	}
	if err := s.Serve(); err != nil && err != io.EOF {
		log.Fatal(err)
	}
}
