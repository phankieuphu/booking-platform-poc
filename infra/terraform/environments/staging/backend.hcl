# terraform init -backend-config=environments/staging/backend.hcl  (after uncommenting backend.tf)
bucket         = "example-hotel-tfstate"
key            = "hotel/staging/terraform.tfstate"
region         = "us-east-1"
dynamodb_table = "example-hotel-tflock"
encrypt        = true
