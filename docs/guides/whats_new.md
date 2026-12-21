---
page_title: "_What's New"
description: |-
 This guide explains new features that are part of this release
---

# What's New

## v2.4.0

Version 2.4.0 adds two data sources for looking up Turbonomic entities, so you can find a VM, pod, database, or any other entity by name and use its UUID and metadata in other resources, such as a static `turbonomic_group`. It also adds a data source that brings Turbonomic optimization recommendations to Azure Databricks clusters.

| Data Source | Description |
|---|---|
| [`turbonomic_entity`](../data-sources/entity.md) | Look up one entity by UUID, or by display name and entity type. Returns null attributes with a warning when nothing, or more than one entity, matches |
| [`turbonomic_entities`](../data-sources/entities.md) | List every entity that matches a display name and/or entity type. Returns an empty list when nothing matches |
| [`turbonomic_databricks_cluster`](../data-sources/databricks_cluster.md) | Retrieve the recommended driver and worker node types and worker counts for an Azure Databricks cluster. Falls back to the current cluster settings when no scale action is pending |

The entity data sources return the entity's UUID, class, state, environment type, tags, discovering target, and, for cloud entities, the provider, account, region, and instance type.

### Azure Databricks cluster recommendations

Use the recommended driver type, node type, and min/max workers to right-size a `databricks_cluster` resource:

```terraform
data "turbonomic_databricks_cluster" "etl" {
  cluster_name = "etl-cluster"
}

resource "databricks_cluster" "etl" {
  cluster_name        = data.turbonomic_databricks_cluster.etl.cluster_name
  spark_version       = "15.4.x-scala2.12"
  driver_node_type_id = data.turbonomic_databricks_cluster.etl.new_driver_type
  node_type_id        = data.turbonomic_databricks_cluster.etl.new_node_type

  autoscale {
    min_workers = data.turbonomic_databricks_cluster.etl.new_min_workers
    max_workers = data.turbonomic_databricks_cluster.etl.new_max_workers
  }
}
```
