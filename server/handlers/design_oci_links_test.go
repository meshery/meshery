package handlers

import (
	"archive/tar"
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRegularOCIArchive(t *testing.T) {
	const manifest = `[{"Config":"config","Layers":["layer"]}]`
	makeTar := func(t *testing.T, manifest string) []byte {
		t.Helper()
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, f := range []struct{ name, data string }{
			{"manifest.json", manifest}, {"config", "{}"}, {"layer", "content"},
		} {
			require.NoError(t, tw.WriteHeader(&tar.Header{Name: f.name, Typeflag: tar.TypeReg, Size: int64(len(f.data))}))
			_, err := io.WriteString(tw, f.data)
			require.NoError(t, err)
		}
		require.NoError(t, tw.Close())
		return buf.Bytes()
	}

	plain := makeTar(t, manifest)
	require.Nil(t, regularOCIArchive(plain))
	for _, invalid := range []string{"invalid", "[]", `[{"Config":"config","Layers":["missing"]}]`} {
		require.Nil(t, regularOCIArchive(linkedOCIArchive(t, makeTar(t, invalid))))
	}
	linked := linkedOCIArchive(t, plain)
	original := bytes.Clone(linked)
	result := regularOCIArchive(linked)
	require.NotEmpty(t, result)
	require.Equal(t, original, linked)
	require.LessOrEqual(t, len(result), len(linked))
	r := tar.NewReader(bytes.NewReader(result))
	got := make(map[string]string)
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		require.Equal(t, byte(tar.TypeReg), h.Typeflag)
		data, err := io.ReadAll(r)
		require.NoError(t, err)
		got[h.Name] = string(data)
	}
	require.Equal(t, map[string]string{"manifest.json": manifest, "config": "{}", "layer": "content"}, got)
	require.Nil(t, regularOCIArchive(linked[:len(linked)/2]))

	t.Run("hard link to PAX sparse layer", func(t *testing.T) {
		archive := makeTar(t, `[{"Config":"config","Layers":["alias"]}]`)
		var buf bytes.Buffer
		buf.Write(archive[:len(archive)-1024])
		tw := tar.NewWriter(&buf)
		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name: "sparse", Size: 2, Format: tar.FormatPAX,
			PAXRecords: map[string]string{
				"XNU.sparse.size":      "3",
				"XNU.sparse.numblocks": "2",
				"XNU.sparse.map":       "0,1,2,1",
			},
		}))
		_, err := io.WriteString(tw, "ab")
		require.NoError(t, err)
		require.NoError(t, tw.Close())
		sparse := bytes.ReplaceAll(buf.Bytes(), []byte("XNU.sparse."), []byte("GNU.sparse."))
		projected := regularOCIArchive(appendOCIHardLink(t, sparse, "alias", "sparse"))
		layer, ok := fileInTar(projected, "alias")
		require.True(t, ok)
		require.Equal(t, "a\x00b", layer)
	})

	for _, tt := range []struct{ name, target string }{
		{"dangling", "missing"}, {"cycle", "cycle"}, {"absolute", "/config"}, {"escape", "../config"},
		{"duplicate", "members/config"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			name := tt.name
			if name == "duplicate" {
				name = "config"
			}
			require.Nil(t, regularOCIArchive(appendOCIHardLink(t, linked, name, tt.target)))
		})
	}
}

func appendOCIHardLink(t *testing.T, archive []byte, name, target string) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.Write(archive[:len(archive)-1024])
	tw := tar.NewWriter(&buf)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeLink, Linkname: target}))
	require.NoError(t, tw.Close())
	return buf.Bytes()
}
