//go:build unix

package token

import "syscall"

// O_NONBLOCK: the open of a pipe with no writer returns at once. No effect on a regular file.
const openFlags = syscall.O_NONBLOCK
