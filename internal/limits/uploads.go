// Package limits defines upload limits shared by authentication and the API.
package limits

const (
	ReferenceBytes = 500_000_000
	// Four separately padded Base64 strings plus room for JSON and metadata.
	RequestBodyBytes = ((ReferenceBytes+2)/3)*4 + 1_000_000
)
