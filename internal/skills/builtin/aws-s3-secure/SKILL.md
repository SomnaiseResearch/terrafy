---
name: aws-s3-secure
description: "Create S3 buckets with the separate configuration resources of AWS provider 4 and later, secure by default: encryption, public access block, ownership controls, TLS-only policy, versioning, logging and lifecycle."
---
# Secure S3 buckets

Since AWS provider 4, bucket settings are separate resources. A secure bucket:

```hcl
resource "aws_s3_bucket" "this" {
  bucket = var.name
}

resource "aws_s3_bucket_public_access_block" "this" {
  bucket                  = aws_s3_bucket.this.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "this" {
  bucket = aws_s3_bucket.this.id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_server_side_encryption_configuration" "this" {
  bucket = aws_s3_bucket.this.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm     = "aws:kms"
      kms_master_key_id = aws_kms_key.this.arn
    }
    bucket_key_enabled = true
  }
}

resource "aws_s3_bucket_versioning" "this" {
  bucket = aws_s3_bucket.this.id
  versioning_configuration {
    status = "Enabled"
  }
}

data "aws_iam_policy_document" "tls_only" {
  statement {
    sid     = "DenyInsecureTransport"
    effect  = "Deny"
    actions = ["s3:*"]
    resources = [aws_s3_bucket.this.arn, "${aws_s3_bucket.this.arn}/*"]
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

resource "aws_s3_bucket_policy" "this" {
  bucket = aws_s3_bucket.this.id
  policy = data.aws_iam_policy_document.tls_only.json
}
```
Add as needed: `aws_s3_bucket_logging` (to a separate log bucket), `aws_s3_bucket_lifecycle_configuration` (expire noncurrent versions, abort incomplete multipart uploads), object lock for compliance data.

Notes:
- SSE-S3 (`AES256`) is fine for many buckets; scanners often ask for customer managed KMS keys, which cost money per key and request. Decide with the user.
- The policy and the public access block depend on each other in some setups; add `depends_on = [aws_s3_bucket_public_access_block.this]` to the policy if apply reports conflicts.
- Bucket names are global: use a prefix or `bucket_prefix`.
- Verify argument names with `tf_schema` for the locked provider version.
