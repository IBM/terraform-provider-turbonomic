# List every container pod and read their UUIDs
data "turbonomic_entities" "pods" {
  class_name = "ContainerPod"
}

output "pod_uuids" {
  value = [for e in data.turbonomic_entities.pods.entities : e.uuid]
}
