package main

import rego.v1

deny contains "RDS must use private connectivity" if {
    some db in input.resource.aws_db_instance[_]
    db.publicly_accessible == true
}

deny contains "Production databases require deletion protection" if {
    some db in input.resource.aws_db_instance[_]
    lower(db.tags.Environment) == "prod"
    object.get(db, "deletion_protection", false) == false
}

deny contains "S3 state backends must enable encryption" if {
    some backend in input.terraform[_].backend.s3
    object.get(backend, "encrypt", false) == false
}

deny contains "Azure storage must use HTTPS" if {
    some store in input.resource.azurerm_storage_account[_]
    store.https_traffic_only_enabled == false
}

deny contains "Cloud SQL must disable public IPv4" if {
    some db in input.resource.google_sql_database_instance[_]
    db.settings[_].ip_configuration[_].ipv4_enabled == true
}
