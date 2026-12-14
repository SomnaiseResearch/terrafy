data "external" "token" {
  program = ["bash", "${path.module}/get-token.sh"]
}

check "health" {
  data "external" "probe" {
    program = ["curl", "-s", "https://example.com"]
  }
  assert {
    condition     = true
    error_message = "unreachable"
  }
}

resource "terraform_data" "bootstrap" {
  provisioner "local-exec" {
    command = "echo hello > /tmp/out"
  }
}

data "aws_caller_identity" "current" {}

module "web" {
  source = "./modules/web"
}

module "remote" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "~> 5.0"
}
