data "turbonomic_databricks_cluster" "etl" {
  cluster_name = "etl-cluster"

  # Optional: set it when the same cluster name exists in more than one workspace.
  # workspace_url = "https://adb-1234567890123456.7.azuredatabricks.net/"

  # Optional: set it when several clusters in the same workspace share the same name.
  # cluster_id = "0518-055426-2t3btlma"
}

# Use the recommendations, which fall back to the current settings of the cluster
# when Turbonomic has no active scale action.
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
