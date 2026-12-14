# terraform init -backend-config=environments/prod/backend.hcl  (after uncommenting backend.tf)
bucket         = "example-hotel-tfstate"
key            = "hotel/prod/terraform.tfstate"
region         = "us-east-1"
dynamodb_table = "example-hotel-tflock"
encrypt        = true
