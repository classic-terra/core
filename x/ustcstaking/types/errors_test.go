package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestErrorCodesStartAtTwo(t *testing.T) {
	require.Equal(t, uint32(2), ErrInvalidDenom.ABCICode())
	require.Equal(t, uint32(19), ErrCorruptOwnerIndex.ABCICode())
}
