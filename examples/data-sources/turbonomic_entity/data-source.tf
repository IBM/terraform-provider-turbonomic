# Look up an entity directly by its UUID
data "turbonomic_entity" "db_server" {
  uuid = "74928401827419"
}

output "db_server_name" {
  value = data.turbonomic_entity.db_server.display_name
}
