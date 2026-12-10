package imagecheck

import (
	"encoding/json"
	"io"
)

func decodeLimited(r io.Reader, v any) error {
	return json.NewDecoder(io.LimitReader(r, maxBody)).Decode(v)
}
