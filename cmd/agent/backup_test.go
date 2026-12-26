// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"strings"
	"testing"
	"testing/iotest"
)

func TestNoDefiner(t *testing.T) {
	long := "INSERT INTO t VALUES ('" + strings.Repeat("DEFINER=`a`@`b` x", 200000) + "');\n"
	in := "/*!50013 DEFINER=`root`@`localhost` SQL SECURITY DEFINER */\nCREATE DEFINER=`a``b`@`%` PROCEDURE p()\nINSERT INTO t VALUES ('DEFINER=`a`@`b`');\n" + long + "/*!50017 DEFINER=`x`@`y`*/ /*!50003 TRIGGER"
	want := "/*!50013  SQL SECURITY DEFINER */\nCREATE  PROCEDURE p()\nINSERT INTO t VALUES ('DEFINER=`a`@`b`');\n" + long + "/*!50017 */ /*!50003 TRIGGER"
	for name, r := range map[string]int{"whole": 0, "halves": 1} {
		var out strings.Builder
		src := strings.NewReader(in)
		var err error
		if r == 0 {
			err = noDefiner(src, &out)
		} else {
			err = noDefiner(iotest.HalfReader(src), &out)
		}
		if err != nil || out.String() != want {
			t.Errorf("%s: %v, %d bytes, want %d", name, err, out.Len(), len(want))
		}
	}
}
