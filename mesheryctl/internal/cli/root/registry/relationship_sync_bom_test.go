package registry

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadExistingRelationshipsFromCSV_SkipsUTF8BOM(t *testing.T) {
	content := "Model,Version,Filename\nkubernetes,v1.31.0,edge-binding-mount.json\n"
	load := func(t *testing.T, content string) *relationshipSheetIndex {
		t.Helper()
		csvPath := filepath.Join(t.TempDir(), "relationships.csv")
		require.NoError(t, os.WriteFile(csvPath, []byte(content), 0o600))

		index, err := loadExistingRelationshipsFromCSV(csvPath, "")
		require.NoError(t, err)
		return index
	}

	want := load(t, content)
	require.NotEmpty(t, want.exactRows)

	assert.Equal(t, want, load(t, "\ufeff"+content))
}
