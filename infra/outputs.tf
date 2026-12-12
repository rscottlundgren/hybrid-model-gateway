output "region" {
  description = "Region the stack is deployed in."
  value       = data.aws_region.current.region
}
