# The gateway's container images.

resource "aws_ecr_repository" "gateway" {
  name = "${var.project}/gateway"

  # A tag always means the same image: deploys name an exact build (the git
  # commit), and nobody can push over it.
  image_tag_mutability = "IMMUTABLE"

  # Every push is scanned for known vulnerabilities in its packages.
  image_scanning_configuration {
    scan_on_push = true
  }

  encryption_configuration {
    encryption_type = "AES256"
  }
}

# Keep the last 10 images; older ones are deleted, which also keeps the
# storage cost at nothing.
resource "aws_ecr_lifecycle_policy" "gateway" {
  repository = aws_ecr_repository.gateway.name
  policy = jsonencode({
    rules = [{
      rulePriority = 1
      description  = "Keep the 10 most recent images"
      selection = {
        tagStatus   = "any"
        countType   = "imageCountMoreThan"
        countNumber = 10
      }
      action = { type = "expire" }
    }]
  })
}
