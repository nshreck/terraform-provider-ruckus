provider "ruckus" {
  host                 = "https://sz.example.com:8443"
  username             = var.username
  password             = var.password
  api_version          = "v13_1"
  insecure_skip_verify = false
  timeout_seconds      = 30
}
