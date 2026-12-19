plugin "terraform" {
  enabled = true
  preset  = "all"
}

# Each root declares its resources by topic, not in one main.tf.
rule "terraform_standard_module_structure" {
  enabled = false
}
