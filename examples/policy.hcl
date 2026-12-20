# Apply to a dedicated identity. The KV v2 mount is named "it".
path "it/metadata/certificates/*" {
  capabilities = ["list", "read"]
}

path "it/metadata/tokens/*" {
  capabilities = ["list", "read"]
}
