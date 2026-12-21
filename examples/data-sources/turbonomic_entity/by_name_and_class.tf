# Look up an entity by display name and class, then use its metadata
data "turbonomic_entity" "app_vm" {
  display_name = "payment-service-prod-01"
  class_name   = "VirtualMachine"
}

output "app_vm_region" {
  value = data.turbonomic_entity.app_vm.cloud_details.region
}

# Reference the entity UUID in a static group
resource "turbonomic_group" "custom_app_group" {
  display_name     = "Prod Payment VMs"
  group_type       = "VirtualMachine"
  is_static        = true
  member_uuid_list = [data.turbonomic_entity.app_vm.uuid]
}
