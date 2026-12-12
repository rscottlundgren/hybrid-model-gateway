# Guardrails: properties of the stack that must not drift, checked on every
# push. The providers are mocks, so the tests plan without AWS credentials
# and touch nothing real.

mock_provider "aws" {}

mock_provider "aws" {
  alias = "dns_parent"
}

mock_provider "random" {}

variables {
  image_tag = "test" # skip the lookup of the latest pushed image
}

override_data {
  target = data.aws_availability_zones.available
  values = { names = ["us-east-1a", "us-east-1b"] }
}

run "ollama_is_never_public" {
  command = plan

  assert {
    condition     = aws_vpc_security_group_ingress_rule.relay_ollama_from_vpc.cidr_ipv4 == var.vpc_cidr
    error_message = "Port 11434 on the relay must be open to the VPC only."
  }

  assert {
    condition = alltrue([
      aws_vpc_security_group_ingress_rule.relay_wireguard.ip_protocol == "udp",
      aws_vpc_security_group_ingress_rule.relay_wireguard.from_port == 51820,
      aws_vpc_security_group_ingress_rule.relay_wireguard.to_port == 51820,
    ])
    error_message = "The only port open to the internet on the relay is UDP 51820."
  }
}

run "relay_is_locked_down" {
  command = plan

  assert {
    condition     = aws_instance.relay.metadata_options[0].http_tokens == "required"
    error_message = "The relay must require IMDSv2."
  }

  assert {
    condition     = aws_instance.relay.root_block_device[0].encrypted
    error_message = "The relay's disk must be encrypted."
  }

  assert {
    condition     = aws_instance.relay.source_dest_check == false
    error_message = "The relay forwards to the tunnel, so its source/destination check must be off."
  }
}

run "gateway_tasks_are_private" {
  command = plan

  assert {
    condition     = aws_ecs_service.gateway.network_configuration[0].assign_public_ip == false
    error_message = "Gateway tasks must not get public IP addresses."
  }

  assert {
    condition     = aws_vpc_security_group_ingress_rule.tasks_from_alb.from_port == 8080 && aws_vpc_security_group_ingress_rule.tasks_from_alb.cidr_ipv4 == null
    error_message = "Tasks accept traffic only from the load balancer's security group."
  }
}

run "load_balancer_fits_streaming" {
  command = plan

  assert {
    condition     = aws_lb.main.idle_timeout == 600
    error_message = "The ALB idle timeout must be 600 s for long streams (ADR-0002)."
  }

  assert {
    condition     = aws_lb_listener.http.default_action[0].type == "redirect"
    error_message = "Plain HTTP must redirect to HTTPS."
  }

  assert {
    condition     = aws_lb_listener.https.default_action[0].fixed_response[0].status_code == "401"
    error_message = "Requests without the token must get 401, not reach the gateway."
  }
}

run "images_are_immutable_and_scanned" {
  command = plan

  assert {
    condition     = aws_ecr_repository.gateway.image_tag_mutability == "IMMUTABLE"
    error_message = "Image tags must be immutable."
  }

  assert {
    condition     = aws_ecr_repository.gateway.image_scanning_configuration[0].scan_on_push
    error_message = "Images must be scanned on push."
  }
}

run "vpc_cannot_overlap_home" {
  command = plan

  variables {
    vpc_cidr = "10.0.0.0/16"
  }

  expect_failures = [var.vpc_cidr]
}
