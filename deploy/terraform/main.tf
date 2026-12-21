# The Google Cloud side of the gateway. Network, data and identity don't know
# what runs the containers. Only module.cloudrun and module.loadbalancer are
# specific to Cloud Run, and platform = "none" leaves them out.

locals {
  cloudrun = var.platform == "cloudrun"

  # Which role may talk to what. serve has no way into Postgres.
  database_roles = toset(["admin", "worker", "migrate"])
  valkey_roles   = toset(["serve", "admin", "worker"])
}

resource "google_project_service" "this" {
  for_each = toset([
    "artifactregistry.googleapis.com",
    "certificatemanager.googleapis.com",
    "cloudkms.googleapis.com",
    "compute.googleapis.com",
    "dns.googleapis.com",
    "iam.googleapis.com",
    "iamcredentials.googleapis.com",
    "memorystore.googleapis.com",
    "monitoring.googleapis.com",
    "networkconnectivity.googleapis.com",
    "run.googleapis.com",
    "secretmanager.googleapis.com",
    "servicenetworking.googleapis.com",
    "sqladmin.googleapis.com",
    "sts.googleapis.com",
    "telemetry.googleapis.com",
  ])

  service            = each.key
  disable_on_destroy = false
}

module "network" {
  source = "./modules/network"

  name        = var.name
  region      = var.region
  subnet_cidr = var.subnet_cidr

  depends_on = [google_project_service.this]
}

module "identity" {
  source = "./modules/identity"

  project_id     = var.project_id
  name           = var.name
  database_roles = local.database_roles
  valkey_roles   = local.valkey_roles
  kubernetes     = var.kubernetes

  depends_on = [google_project_service.this]
}

module "storage" {
  source = "./modules/storage"

  project_id          = var.project_id
  name                = var.name
  region              = var.region
  labels              = var.labels
  secrets             = var.secrets
  service_accounts    = module.identity.emails
  sealing_roles       = var.stored_content ? ["serve", "admin"] : ["serve"]
  deletion_protection = var.deletion_protection

  depends_on = [google_project_service.this]
}

module "database" {
  source = "./modules/database"

  name                = var.name
  region              = var.region
  labels              = var.labels
  settings            = var.database
  network_id          = module.network.network_id
  peering             = module.network.private_services_connection
  users               = { for role in local.database_roles : role => module.identity.emails[role] }
  deletion_protection = var.deletion_protection
}

module "valkey" {
  source = "./modules/valkey"

  project_id          = var.project_id
  name                = var.name
  region              = var.region
  labels              = var.labels
  settings            = var.valkey
  network_id          = module.network.network_id
  connection_policy   = module.network.valkey_connection_policy
  deletion_protection = var.deletion_protection
}

module "registry" {
  source = "./modules/registry"
  count  = var.use_registry_mirror ? 1 : 0

  name   = var.name
  region = var.region
  labels = var.labels

  depends_on = [google_project_service.this]
}

module "cloudrun" {
  source = "./modules/cloudrun"
  count  = local.cloudrun ? 1 : 0

  project_id          = var.project_id
  name                = var.name
  region              = var.region
  labels              = var.labels
  image               = var.image
  config_object       = var.config_object
  serve               = var.serve
  worker_instances    = var.worker_instances
  network_id          = module.network.network_id
  subnet_id           = module.network.subnet_id
  service_accounts    = module.identity.emails
  valkey_ca           = module.valkey.ca_certificates
  database_ca         = module.database.ca_certificate
  deletion_protection = var.deletion_protection
  migrate_timeout     = var.migrate_timeout

  depends_on = [module.storage, module.database]
}

module "loadbalancer" {
  source = "./modules/loadbalancer"
  count  = local.cloudrun ? 1 : 0

  name                       = var.name
  region                     = var.region
  labels                     = var.labels
  domains                    = var.domains
  services                   = { api = module.cloudrun[0].serve_name, admin = module.cloudrun[0].admin_name }
  admin_allowed_cidrs        = var.admin_allowed_cidrs
  api_allowed_cidrs          = var.api_allowed_cidrs
  extra_paths                = var.extra_paths
  scim                       = var.scim
  requests_per_minute_per_ip = var.requests_per_minute_per_ip

  depends_on = [google_project_service.this]
}

module "monitoring" {
  source = "./modules/monitoring"

  project_id            = var.project_id
  name                  = var.name
  labels                = var.labels
  notification_channels = var.notification_channels
  valkey_instance       = module.valkey.instance_id
  database_instance     = module.database.instance_name
  secret_readers        = values(module.identity.emails)

  depends_on = [google_project_service.this]
}

module "ci" {
  source = "./modules/ci"
  count  = var.github == null ? 0 : 1

  project_id       = var.project_id
  name             = var.name
  github           = var.github
  service_accounts = module.identity.service_account_ids
  config_bucket    = module.storage.buckets["config"]
  policies_bucket  = module.storage.buckets["policies"]
  limits_bucket    = module.storage.buckets["limits"]
  cloudrun         = local.cloudrun
}
