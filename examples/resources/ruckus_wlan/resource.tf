data "ruckus_zone" "hq" {
  name = "HQ"
}

resource "ruckus_wlan_group" "staff" {
  zone_id = data.ruckus_zone.hq.id
  name    = "staff"
}

resource "ruckus_wlan" "staff" {
  zone_id     = data.ruckus_zone.hq.id
  name        = "Staff"
  ssid        = "Staff"
  description = "Staff wireless network"
  group_id    = ruckus_wlan_group.staff.id

  encryption {
    mode       = "WPA2"
    passphrase = var.staff_psk
    algorithm  = "AES"
  }

  vlan {
    access_vlan = 100
  }

  advanced_options {
    client_isolation_enabled = true
  }
}
