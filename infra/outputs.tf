output "region" {
  description = "Region the stack is deployed in."
  value       = data.aws_region.current.region
}

output "vpc_id" {
  description = "The VPC."
  value       = aws_vpc.main.id
}

output "public_subnet_ids" {
  description = "Subnets for the ALB and the WireGuard relay."
  value       = aws_subnet.public[*].id
}

output "private_subnet_ids" {
  description = "Subnets for the gateway's tasks."
  value       = aws_subnet.private[*].id
}

output "nat_public_ip" {
  description = "The address outbound traffic from the private subnets comes from."
  value       = aws_eip.nat.public_ip
}
