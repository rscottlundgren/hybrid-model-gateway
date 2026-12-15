# DNS and TLS: hmg.studioelif.dev.
#
# studioelif.dev is registered and hosted in Route 53 in a different AWS
# account. Rather than move it, this stack owns only a subdomain: it creates
# the hmg.studioelif.dev zone here, and adds one NS record to the parent
# zone so the internet finds it. Destroying the stack removes that record
# and nothing else in the parent zone (its mail records stay untouched).

# The parent zone's account, reached through its own AWS profile. Only the
# profile's name is in this repository, never its account.
provider "aws" {
  alias   = "dns_parent"
  region  = var.region
  profile = var.dns_parent_profile

  default_tags {
    tags = {
      Project    = var.project
      ManagedBy  = "terraform"
      Repository = "github.com/rscottlundgren/hybrid-model-gateway"
    }
  }
}

locals {
  domain = "${var.subdomain}.${var.parent_domain}"
}

data "aws_route53_zone" "parent" {
  provider     = aws.dns_parent
  name         = var.parent_domain
  private_zone = false
}

resource "aws_route53_zone" "main" {
  name    = local.domain
  comment = "${var.project}: delegated from ${var.parent_domain}"
}

# The delegation: the parent zone points hmg.studioelif.dev at this zone's
# name servers.
resource "aws_route53_record" "delegation" {
  provider = aws.dns_parent
  zone_id  = data.aws_route53_zone.parent.zone_id
  name     = local.domain
  type     = "NS"
  ttl      = 300
  records  = aws_route53_zone.main.name_servers
}

# Only Amazon may issue certificates for this subdomain.
resource "aws_route53_record" "caa" {
  zone_id = aws_route53_zone.main.zone_id
  name    = local.domain
  type    = "CAA"
  ttl     = 3600
  records = ["0 issue \"amazon.com\"", "0 issuewild \"amazon.com\""]
}

# One certificate for the subdomain and everything under it
# (api.hmg.studioelif.dev and any later names), validated through DNS and
# renewed by ACM on its own as long as the validation record stays.
resource "aws_acm_certificate" "main" {
  domain_name               = local.domain
  subject_alternative_names = ["*.${local.domain}"]
  validation_method         = "DNS"

  lifecycle {
    create_before_destroy = true
  }
}

# Keyed by the names this file asks for, which are known before anything
# exists (the validation records' own names aren't, until ACM makes the
# certificate). The apex and the wildcard get the same record, so
# allow_overwrite lets both entries write it.
locals {
  cert_names = toset([local.domain, "*.${local.domain}"])
}

resource "aws_route53_record" "cert_validation" {
  for_each = local.cert_names

  zone_id         = aws_route53_zone.main.zone_id
  name            = one([for o in aws_acm_certificate.main.domain_validation_options : o.resource_record_name if o.domain_name == each.key])
  type            = one([for o in aws_acm_certificate.main.domain_validation_options : o.resource_record_type if o.domain_name == each.key])
  ttl             = 300
  records         = [one([for o in aws_acm_certificate.main.domain_validation_options : o.resource_record_value if o.domain_name == each.key])]
  allow_overwrite = true
}

# Waits until ACM has seen the records and issued the certificate. It can
# only succeed once the delegation above is live.
resource "aws_acm_certificate_validation" "main" {
  certificate_arn         = aws_acm_certificate.main.arn
  validation_record_fqdns = [for r in aws_route53_record.cert_validation : r.fqdn]
  depends_on              = [aws_route53_record.delegation]

  timeouts {
    create = "15m"
  }
}
