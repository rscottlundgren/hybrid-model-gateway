# Guardrails: properties of the stack that must not drift, checked on every
# push. The providers are mocks, so the tests plan without AWS credentials
# and touch nothing real.

mock_provider "aws" {}

mock_provider "aws" {
  alias = "dns_parent"
}

variables {
  image_tag         = "test" # skip the lookups of the latest pushed images
  grafana_image_tag = "test"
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
    condition     = aws_lb_listener.https.default_action[0].type == "forward"
    error_message = "HTTPS goes to the gateway, which checks API keys itself (ADR-0003)."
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

run "slo_burn_thresholds" {
  command = plan

  assert {
    condition = alltrue([
      abs(aws_cloudwatch_metric_alarm.burn["fast_long"].threshold - 0.144) < 1e-9,
      abs(aws_cloudwatch_metric_alarm.burn["fast_short"].threshold - 0.144) < 1e-9,
      abs(aws_cloudwatch_metric_alarm.burn["slow_long"].threshold - 0.06) < 1e-9,
      abs(aws_cloudwatch_metric_alarm.burn["slow_short"].threshold - 0.06) < 1e-9,
    ])
    error_message = "Burn thresholds must be 14.4x and 6x a 1% error budget (99% SLO)."
  }

  assert {
    condition = alltrue([
      for k, want in { fast_long = 3600, slow_long = 21600 } :
      alltrue([for q in aws_cloudwatch_metric_alarm.burn[k].metric_query : alltrue([for m in q.metric : m.period == want])])
    ])
    error_message = "Long windows must be 1 h (fast) and 6 h (slow)."
  }
}

run "alerts_reach_the_topic" {
  command = plan

  variables {
    alert_email = "alerts@example.com"
  }

  assert {
    condition = alltrue([
      for a in aws_cloudwatch_composite_alarm.burn :
      length(a.alarm_actions) == 1 && length(a.ok_actions) == 1
    ])
    error_message = "Both burn alerts must notify the alerts topic when they fire and when they clear."
  }

  assert {
    condition     = aws_cloudwatch_metric_alarm.home_down.evaluation_periods == 3 && aws_cloudwatch_metric_alarm.home_down.datapoints_to_alarm == 3
    error_message = "Home node down needs the breaker opening in 3 minutes out of 3, so one blip doesn't email."
  }

  assert {
    condition     = aws_sns_topic_subscription.alerts_email[0].protocol == "email"
    error_message = "The alert address must be subscribed by email."
  }
}

run "history_is_private_and_capped" {
  command = plan

  assert {
    condition = alltrue([
      for b in aws_s3_bucket_public_access_block.history :
      b.block_public_acls && b.block_public_policy && b.ignore_public_acls && b.restrict_public_buckets
    ])
    error_message = "The history and Athena results buckets must block all public access."
  }

  assert {
    condition     = aws_athena_workgroup.history.configuration[0].bytes_scanned_cutoff_per_query <= 1073741824 && aws_athena_workgroup.history.configuration[0].enforce_workgroup_configuration
    error_message = "Athena queries must be capped at 1 GB scanned, and the cap must not be overridable."
  }

  assert {
    condition     = aws_glue_catalog_table.requests.parameters["projection.enabled"] == "true"
    error_message = "The requests table must use partition projection (ADR-0012)."
  }
}

run "gameday_is_bounded" {
  command = plan

  assert {
    condition     = length(aws_fis_experiment_template.gameday.stop_condition) == 1
    error_message = "The game-day experiment must have a stop condition (the SLO fast-burn alert)."
  }

  assert {
    condition = alltrue([
      for a in aws_fis_experiment_template.gameday.action :
      anytrue([for p in a.parameter : p.key == "startInstancesAfterDuration" && p.value == "PT5M"])
    ])
    error_message = "The relay must come back on its own, 5 minutes after the experiment stops it."
  }
}

# EC2 rejects security group descriptions outside a small character set
# (no apostrophes). An apostrophe once left the relay without egress, and
# then the Grafana EFS group failed to create; this catches it at plan.
run "security_group_descriptions_are_valid" {
  command = plan

  assert {
    condition = alltrue([
      for d in [
        aws_security_group.alb.description, aws_security_group.tasks.description,
        aws_security_group.relay.description, aws_security_group.grafana.description,
        aws_security_group.grafana_efs.description,
      ] : can(regex("^[a-zA-Z0-9. _\\-:/()#,@\\[\\]+=&;{}!$*]{0,255}$", d))
    ])
    error_message = "A security group description uses a character EC2 rejects (an apostrophe?)."
  }
}
