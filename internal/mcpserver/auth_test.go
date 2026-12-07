package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kek-Sec/gopherdrop/internal/mcpserver"
)

func TestTokenVerifier(t *testing.T) {
	token := strings.Repeat("x", 32)
	verify := mcpserver.NewTokenVerifier(token)

	info, err := verify(context.Background(), token, nil)
	require.NoError(t, err)
	assert.Equal(t, "mcp", info.UserID)

	for _, bad := range []string{"", strings.Repeat("y", 32), token + "x", token[:31]} {
		_, err := verify(context.Background(), bad, nil)
		require.Error(t, err)
		assert.ErrorIs(t, err, auth.ErrInvalidToken)
	}
}

func TestTokenVerifierEmptyExpectedRejectsAll(t *testing.T) {
	verify := mcpserver.NewTokenVerifier("")
	for _, tok := range []string{"", "anything", strings.Repeat("x", 32)} {
		_, err := verify(context.Background(), tok, nil)
		require.Error(t, err)
		assert.ErrorIs(t, err, auth.ErrInvalidToken)
	}
}

func TestMaxRequestBodyBytes(t *testing.T) {
	assert.EqualValues(t, 4*((1<<20+2)/3)+64<<10, mcpserver.MaxRequestBodyBytes(1<<20))
	assert.EqualValues(t, 64<<10, mcpserver.MaxRequestBodyBytes(0))
}
