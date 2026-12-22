max_lease_ttl = "87600h"
api_addr      = "http://openbao:8200"
cluster_addr  = "http://openbao:8201"

storage "raft" {
  path    = "/openbao/file"
  node_id = "openbao"
}

listener "tcp" {
  address     = "0.0.0.0:8200"
  tls_disable = true
}

seal "static" {
  current_key_id = "dev"
  current_key    = "env://BAO_SEAL_KEY"
}

initialize "namespace" {
  request "create" {
    operation = "update"
    path      = "sys/namespaces/kourou"
  }
}

initialize "transit" {
  request "mount" {
    operation = "update"
    path      = "kourou/sys/mounts/transit"
    data = {
      type = "transit"
    }
  }
  request "master-key" {
    operation = "update"
    path      = "kourou/transit/keys/kourou"
  }
}

initialize "policies" {
  request "api" {
    operation = "update"
    path      = "sys/policies/acl/kourou-api"
    data = {
      policy = <<-EOT
        path "kourou/transit/keys/kourou" { capabilities = ["read"] }
        path "kourou/transit/datakey/wrapped/kourou" { capabilities = ["update"] }
        path "kourou/transit/encrypt/kourou" { capabilities = ["update"] }
        path "kourou/transit/decrypt/kourou" { capabilities = ["update"] }
      EOT
    }
  }
  request "devices" {
    operation = "update"
    path      = "sys/policies/acl/kourou-devices"
    data = {
      policy = <<-EOT
        path "kourou/transit/keys/kourou" { capabilities = ["read"] }
        path "kourou/transit/decrypt/kourou" { capabilities = ["update"] }
      EOT
    }
  }
  request "test" {
    operation = "update"
    path      = "sys/policies/acl/kourou-test"
    data = {
      policy = <<-EOT
        path "kourou/transit/keys/test-*" { capabilities = ["create", "read", "update", "delete"] }
        path "kourou/transit/datakey/wrapped/test-*" { capabilities = ["update"] }
        path "kourou/transit/encrypt/test-*" { capabilities = ["update"] }
        path "kourou/transit/decrypt/test-*" { capabilities = ["update"] }
        path "kourou/transit/rewrap/test-*" { capabilities = ["update"] }
      EOT
    }
  }
  request "rewrap" {
    operation = "update"
    path      = "sys/policies/acl/kourou-rewrap"
    data = {
      policy = <<-EOT
        path "kourou/transit/keys/kourou" { capabilities = ["read"] }
        path "kourou/transit/rewrap/kourou" { capabilities = ["update"] }
      EOT
    }
  }
}

initialize "tokens" {
  request "api" {
    operation = "update"
    path      = "auth/token/create"
    data = {
      id        = "kourou-api"
      policies  = ["kourou-api"]
      no_parent = true
      ttl       = "87600h"
    }
  }
  request "devices" {
    operation = "update"
    path      = "auth/token/create"
    data = {
      id        = "kourou-devices"
      policies  = ["kourou-devices"]
      no_parent = true
      ttl       = "87600h"
    }
  }
  request "test" {
    operation = "update"
    path      = "auth/token/create"
    data = {
      id        = "kourou-test"
      policies  = ["kourou-test"]
      no_parent = true
      ttl       = "87600h"
    }
  }
  request "rewrap" {
    operation = "update"
    path      = "auth/token/create"
    data = {
      id        = "kourou-rewrap"
      policies  = ["kourou-rewrap"]
      no_parent = true
      ttl       = "87600h"
    }
  }
}
