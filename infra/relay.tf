# The WireGuard relay: the fixed point the home node dials out to.
#
# The home router accepts no inbound connections, so the tunnel is built
# from the home side: the ThinkCentre connects out to this instance's
# Elastic IP and keeps the connection open. The gateway's tasks then reach
# the home model through the relay (route added in a later bundle).
#
#   tunnel addresses  relay 10.8.0.1, home node 10.8.0.2 (10.8.0.0/24)
#   open to the world UDP 51820 only; no SSH, administered through SSM
#
# Each end generates its own WireGuard private key on the machine itself.
# Only public keys travel, through SSM Parameter Store, so no private key
# is ever in Terraform state or git.

locals {
  tunnel_cidr     = "10.8.0.0/24"
  relay_tunnel_ip = "10.8.0.1"
  home_tunnel_ip  = "10.8.0.2"
  wireguard_port  = 51820
  param_prefix    = "/${var.project}/wireguard"
}

# Canonical publishes the current Ubuntu image IDs in Parameter Store, so
# this always finds the latest 26.04 build, the same release as the home node.
data "aws_ssm_parameter" "ubuntu" {
  name = "/aws/service/canonical/ubuntu/server/26.04/stable/current/arm64/hvm/ebs-gp3/ami-id"
}

# The relay writes its public key here on first boot; the home node reads it.
# Terraform creates the parameter so destroy removes it, but leaves the
# value to the instance.
resource "aws_ssm_parameter" "relay_public_key" {
  name        = "${local.param_prefix}/relay-public-key"
  description = "WireGuard public key of the relay, written by the relay itself."
  type        = "String"
  value       = "pending"

  lifecycle {
    ignore_changes = [value]
  }
}

resource "aws_security_group" "relay" {
  name        = "${var.project}-relay"
  description = "WireGuard relay: the tunnel port only"
  vpc_id      = aws_vpc.main.id
  tags        = { Name = "${var.project}-relay" }
}

# The home node's public address changes (home internet, hotspot), so the
# port is open to all; WireGuard answers nothing to a packet without a known
# key, so the port looks closed to anyone else.
resource "aws_vpc_security_group_ingress_rule" "relay_wireguard" {
  security_group_id = aws_security_group.relay.id
  description       = "WireGuard from the home node"
  ip_protocol       = "udp"
  from_port         = local.wireguard_port
  to_port           = local.wireguard_port
  cidr_ipv4         = "0.0.0.0/0"
}

# The gateway's tasks reach Ollama on the home node through the relay; the
# forwarded packets pass this group on the way in.
resource "aws_vpc_security_group_ingress_rule" "relay_ollama_from_vpc" {
  security_group_id = aws_security_group.relay.id
  description       = "Ollama on the home node, from tasks in the VPC"
  ip_protocol       = "tcp"
  from_port         = 11434
  to_port           = 11434
  cidr_ipv4         = var.vpc_cidr
}

resource "aws_vpc_security_group_egress_rule" "relay_all" {
  security_group_id = aws_security_group.relay.id
  description       = "Packages, SSM, and replies through the tunnel"
  ip_protocol       = "-1"
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_iam_role" "relay" {
  name = "${var.project}-relay"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "ec2.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "relay_ssm" {
  role       = aws_iam_role.relay.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

# The relay may publish its own public key, and nothing else.
resource "aws_iam_role_policy" "relay_key" {
  name = "publish-wireguard-key"
  role = aws_iam_role.relay.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["ssm:PutParameter"]
      Resource = aws_ssm_parameter.relay_public_key.arn
    }]
  })
}

resource "aws_iam_instance_profile" "relay" {
  name = "${var.project}-relay"
  role = aws_iam_role.relay.name
}

resource "aws_instance" "relay" {
  ami                    = data.aws_ssm_parameter.ubuntu.insecure_value
  instance_type          = "t4g.micro"
  subnet_id              = aws_subnet.public[0].id
  vpc_security_group_ids = [aws_security_group.relay.id]
  iam_instance_profile   = aws_iam_instance_profile.relay.name

  # The relay forwards packets that are neither from nor to itself (VPC to
  # home node and back), which EC2 drops unless this check is off.
  source_dest_check = false

  user_data = templatefile("${path.module}/relay-init.sh.tftpl", {
    relay_tunnel_ip = local.relay_tunnel_ip
    tunnel_prefix   = split("/", local.tunnel_cidr)[1]
    port            = local.wireguard_port
    key_parameter   = aws_ssm_parameter.relay_public_key.name
    region          = var.region
  })
  user_data_replace_on_change = true

  # Instance metadata only through session tokens (IMDSv2).
  metadata_options {
    http_tokens   = "required"
    http_endpoint = "enabled"
  }

  root_block_device {
    volume_type = "gp3"
    volume_size = 8
    encrypted   = true
  }

  tags = { Name = "${var.project}-relay" }

  # A newer Ubuntu image shouldn't replace a working relay (and its key)
  # on the next apply.
  lifecycle {
    ignore_changes = [ami]
  }
}

# A fixed address for the home node to dial, whatever happens to the
# instance.
resource "aws_eip" "relay" {
  domain   = "vpc"
  instance = aws_instance.relay.id
  tags     = { Name = "${var.project}-relay" }
}

# The private subnets reach the tunnel (and the home node behind it)
# through the relay. Replies come back the same way: the home node's
# WireGuard allows the VPC's range.
resource "aws_route" "private_to_tunnel" {
  route_table_id         = aws_route_table.private.id
  destination_cidr_block = local.tunnel_cidr
  network_interface_id   = aws_instance.relay.primary_network_interface_id
}
