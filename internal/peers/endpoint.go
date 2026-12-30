package peers

import "github.com/Cycl0o0/OpenDeezer/v4/internal/peers/endpoint"

// Endpoint retains transport and provenance independently of display names.
type Endpoint = endpoint.Endpoint

func ParseEndpoint(addr string) (Endpoint, error) { return endpoint.Parse(addr) }
