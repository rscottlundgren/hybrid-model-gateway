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

output "domain" {
  description = "The subdomain this stack owns."
  value       = local.domain
}

output "name_servers" {
  description = "The subdomain's name servers, as delegated from the parent zone."
  value       = aws_route53_zone.main.name_servers
}

output "certificate_status" {
  description = "ACM's status for the subdomain's certificate."
  value       = aws_acm_certificate.main.status
}

output "relay_public_ip" {
  description = "The Elastic IP the home node dials (WireGuard, UDP 51820)."
  value       = aws_eip.relay.public_ip
}

output "relay_instance_id" {
  description = "The relay's instance, for SSM sessions and commands."
  value       = aws_instance.relay.id
}

output "tunnel" {
  description = "Tunnel addresses and the port the home node dials."
  value = {
    relay_ip = local.relay_tunnel_ip
    home_ip  = local.home_tunnel_ip
    cidr     = local.tunnel_cidr
    port     = local.wireguard_port
  }
}

output "ecr_repository_url" {
  description = "Where scripts/push-image pushes the gateway's image. Contains the account ID, so it is kept out of plan output."
  value       = aws_ecr_repository.gateway.repository_url
  sensitive   = true
}

output "api_url" {
  description = "The gateway's public endpoint."
  value       = "https://${local.api_domain}"
}

output "image_tag" {
  description = "The image the gateway service runs."
  value       = local.image_tag
}

output "api_keys_table" {
  description = "DynamoDB table of API-key hashes (ADR-0003)."
  value       = aws_dynamodb_table.api_keys.name
}

output "dashboard_url" {
  description = "The gateway's CloudWatch dashboard."
  value       = "https://${var.region}.console.aws.amazon.com/cloudwatch/home?region=${var.region}#dashboards/dashboard/${aws_cloudwatch_dashboard.gateway.dashboard_name}"
}

output "grafana_repository_url" {
  description = "Where scripts/push-grafana pushes the Grafana image. Contains the account ID, so it is kept out of plan output."
  value       = aws_ecr_repository.grafana.repository_url
  sensitive   = true
}

output "grafana_url" {
  description = "Grafana, behind the gateway's load balancer."
  value       = "https://${local.grafana_domain}"
}
