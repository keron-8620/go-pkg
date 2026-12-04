//go:build linux

package fileutils

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsACLXattr(t *testing.T) {
	assert.True(t, isACLXattr("system.posix_acl_access"))
	assert.True(t, isACLXattr("system.posix_acl_default"))
	assert.False(t, isACLXattr("user.example"))
	assert.False(t, isACLXattr("security.selinux"))
	assert.False(t, isACLXattr("system.nfs4_acl"))
}
