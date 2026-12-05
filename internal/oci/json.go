package oci

import "encoding/json"

func decodeJSON(data []byte, value any) error { return json.Unmarshal(data, value) }
