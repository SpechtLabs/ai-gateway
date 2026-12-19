# One VPC for the containers, Postgres and Valkey. Nothing in it accepts
# connections from the internet.

resource "google_compute_network" "this" {
  name                    = var.name
  auto_create_subnetworks = false
}

resource "google_compute_subnetwork" "this" {
  name                     = var.name
  region                   = var.region
  network                  = google_compute_network.this.id
  ip_cidr_range            = var.subnet_cidr
  private_ip_google_access = true
}

# --- Postgres: private services access ---------------------------------------

resource "google_compute_global_address" "private_services" {
  name          = "${var.name}-private-services"
  purpose       = "VPC_PEERING"
  address_type  = "INTERNAL"
  prefix_length = 20
  network       = google_compute_network.this.id
}

resource "google_service_networking_connection" "private_services" {
  network                 = google_compute_network.this.id
  service                 = "servicenetworking.googleapis.com"
  reserved_peering_ranges = [google_compute_global_address.private_services.name]
}

# --- Valkey: Private Service Connect -----------------------------------------

resource "google_network_connectivity_service_connection_policy" "valkey" {
  name          = "${var.name}-valkey"
  location      = var.region
  service_class = "gcp-memorystore"
  network       = google_compute_network.this.id

  psc_config {
    subnetworks = [google_compute_subnetwork.this.id]
  }
}

# --- Google's own addresses over the private path ----------------------------

# run.app has to resolve to a private range: the live gateway sends shadow
# copies to the candidate's tagged URL, and the services refuse requests that
# don't come from the VPC or the load balancer. Cloud Run routes 199.36.153.8/30
# into the VPC without sending provider traffic through it.
locals {
  private_google_access = ["199.36.153.8", "199.36.153.9", "199.36.153.10", "199.36.153.11"]
  zones                 = { run = "run.app.", apis = "googleapis.com." }
}

resource "google_dns_managed_zone" "google" {
  for_each = local.zones

  name       = "${var.name}-${each.key}"
  dns_name   = each.value
  visibility = "private"

  private_visibility_config {
    networks {
      network_url = google_compute_network.this.id
    }
  }
}

resource "google_dns_record_set" "google" {
  for_each = local.zones

  managed_zone = google_dns_managed_zone.google[each.key].name
  name         = "*.${each.value}"
  type         = "A"
  ttl          = 300
  rrdatas      = local.private_google_access
}
