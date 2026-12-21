# Several entities can share a display name (for example Google Cloud VMs).
# List them and apply your own logic to pick the right one.
data "turbonomic_entities" "dup_vms" {
  display_name = "vm-dup"
  class_name   = "VirtualMachine"
}

locals {
  prod_vm = one([
    for e in data.turbonomic_entities.dup_vms.entities : e
    if lookup(e.tags, "env", "") == "prod"
  ])
}

output "prod_vm_uuid" {
  value = local.prod_vm.uuid
}
