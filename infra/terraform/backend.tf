# Remote state (example). State contains generated database passwords and connection URLs, so the bucket
# must be private, versioned, and encrypted (SSE-KMS). Uncomment and run
#   terraform init -backend-config=environments/<env>/backend.hcl
# One state per environment (separate key, ideally separate AWS account).
#
# terraform {
#   backend "s3" {
#     bucket         = "example-hotel-tfstate"          # overridden by backend.hcl
#     key            = "hotel/dev/terraform.tfstate"    # overridden by backend.hcl
#     region         = "us-east-1"
#     encrypt        = true
#     dynamodb_table = "example-hotel-tflock"           # table with a "LockID" (S) partition key
#     # Terraform >= 1.10 can instead use S3-native locking:
#     # use_lockfile = true
#   }
# }
