package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEgressLAN(t *testing.T) {
	cfg, err := loadNode(t, "egress_lan: [192.0.2.0/24, '2001:db8::/32']\n")
	require.NoError(t, err)
	require.Len(t, cfg.Orchestrator.EgressLAN, 2)
	_, err = loadNode(t, "egress_lan: [192.0.2.0/33]\n")
	require.Error(t, err)
}
