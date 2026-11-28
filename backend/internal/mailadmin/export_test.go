package mailadmin

// CredentialHeader exposes a credential's header to this package's own tests.
func CredentialHeader(c Credential) string { return c.header }
