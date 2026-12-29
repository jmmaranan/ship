//go:build unix

package preview

import "syscall"

const openNoFollowFlag = syscall.O_NOFOLLOW
