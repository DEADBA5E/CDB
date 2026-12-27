package command

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"

	v2 "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

func TestPack(t *testing.T) {
	minor, err := v2.Minor()
	require.NoError(t, err)
	latest := fmt.Sprintf("v2.%d.cdb", minor)

	t.Run("packs and vacuums", func(t *testing.T) {
		file := sample(t, latest)
		raw, err := sql.Open("sqlite", file)
		require.NoError(t, err)
		_, err = raw.Exec("UPDATE waveforms SET data = zeroblob(400) WHERE kind = 'preview'")
		require.NoError(t, err)
		require.NoError(t, raw.Close())
		code, stdout, stderr := run(t, "pack", "-vacuum", file)
		require.Equal(t, 0, code, stderr)
		require.Contains(t, stdout, file+": packed 1 waveforms")
		db, err := v2.OpenReadOnly(t.Context(), file)
		require.NoError(t, err)
		defer db.Close()
		lib, err := v2.Load(t.Context(), db)
		require.NoError(t, err)
		i := slices.IndexFunc(lib.Waveforms, func(w v2.Waveform) bool { return *w.Kind == "preview" })
		require.NotEqual(t, -1, i)
		require.Nil(t, lib.Waveforms[i].Data)
		data, err := v2.WaveformData(lib.Waveforms[i])
		require.NoError(t, err)
		require.Equal(t, make([]byte, 400), data)

		code, stdout, stderr = run(t, "pack", file)
		require.Equal(t, 0, code, stderr)
		require.Contains(t, stdout, "packed 0 waveforms")
	})

	t.Run("rejects", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			code int
			name string
			want string
		}{
			{args: []string{"pack"}, code: 2, name: "no file", want: "want FILE..."},
			{args: []string{"pack", sample(t, "v2.0.cdb")}, code: 1, name: "older version", want: "run cdb migrate"},
			{args: []string{"pack", sample(t, "v1.cdb")}, code: 1, name: "version 1", want: "version 1"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				code, _, stderr := run(t, tc.args...)
				require.Equal(t, tc.code, code, stderr)
				require.Contains(t, stderr, tc.want)
			})
		}
	})
}
