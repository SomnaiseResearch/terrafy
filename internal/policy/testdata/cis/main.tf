resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}

resource "aws_vpc" "adopted" {
  cidr_block = "10.1.0.0/16"
}

resource "aws_default_security_group" "adopted" {
  vpc_id = aws_vpc.adopted.id
}

resource "aws_flow_log" "adopted" {
  vpc_id       = aws_vpc.adopted.id
  traffic_type = "REJECT"
}

resource "aws_ebs_encryption_by_default" "this" {
  enabled = false
}

resource "aws_efs_file_system" "default" {}

resource "aws_efs_file_system" "plain" {
  encrypted = false
}

resource "aws_s3_bucket" "tls" {
  bucket = "tls"
}

resource "aws_s3_bucket_policy" "tls" {
  bucket = aws_s3_bucket.tls.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Deny"
      Principal = "*"
      Action    = "s3:*"
      Resource  = ["arn:aws:s3:::tls", "arn:aws:s3:::tls/*"]
      Condition = { Bool = { "aws:SecureTransport" = "false" } }
    }]
  })
}

resource "aws_s3_bucket" "doc" {
  bucket = "doc"
}

data "aws_iam_policy_document" "doc_tls" {
  statement {
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = ["arn:aws:s3:::doc/*"]
    principals {
      type        = "*"
      identifiers = ["*"]
    }
    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }
}

resource "aws_s3_bucket_policy" "doc" {
  bucket = aws_s3_bucket.doc.id
  policy = data.aws_iam_policy_document.doc_tls.json
}

resource "aws_s3_bucket" "weak" {
  bucket = "weak"
}

resource "aws_s3_bucket_policy" "weak" {
  bucket = aws_s3_bucket.weak.id
  policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Principal = { AWS = "arn:aws:iam::111122223333:root" }, Action = "s3:GetObject", Resource = "arn:aws:s3:::weak/*" }] })
}

resource "azurerm_storage_account" "open" {
  name = "open"
}

resource "azurerm_storage_account" "firewalled" {
  name = "firewalled"
  network_rules {
    default_action = "Deny"
    ip_rules       = ["203.0.113.10"]
  }
}

resource "azurerm_storage_account" "v5_private" {
  name                  = "v5private"
  public_network_access = "Disabled"
}

resource "azurerm_mssql_firewall_rule" "all" {
  name             = "all"
  server_id        = "sql"
  start_ip_address = "0.0.0.0"
  end_ip_address   = "255.255.255.255"
}

resource "google_bigquery_dataset" "public" {
  dataset_id = "public"
  access {
    role       = "READER"
    iam_member = "allUsers"
  }
}

resource "google_compute_instance" "no_vtpm" {
  name         = "a"
  machine_type = "e2-small"
  zone         = "europe-west3-a"
  shielded_instance_config {
    enable_vtpm = false
  }
}

resource "google_compute_instance" "defaults" {
  name         = "b"
  machine_type = "e2-small"
  zone         = "europe-west3-a"
}

resource "google_compute_subnetwork" "sampled" {
  name          = "s"
  ip_cidr_range = "10.2.0.0/24"
  network       = "default"
  log_config {
    flow_sampling = 0.5
  }
}

resource "google_compute_subnetwork" "full" {
  name          = "f"
  ip_cidr_range = "10.3.0.0/24"
  network       = "default"
  log_config {
    aggregation_interval = "INTERVAL_5_SEC"
    flow_sampling        = 1
    metadata             = "INCLUDE_ALL_METADATA"
  }
}

resource "google_sql_database_instance" "db" {
  name             = "db"
  database_version = "POSTGRES_16"
  settings {
    tier = "db-f1-micro"
    ip_configuration {
      authorized_networks {
        value = "0.0.0.0/0"
      }
    }
  }
}
