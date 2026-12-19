---
pageLayout: home
title: ai-gateway
externalLinkIcon: false

config:
  - type: doc-hero
    hero:
      name: ai-gateway
      text: One endpoint for many AI providers
      tagline: People sign in with their company account. Config decides which models they may use, what they may spend, and which provider may see their data.
      image: /images/specht.png
      actions:
        - text: Run it locally
          link: /local-development.html
          theme: brand
          icon: mdi:laptop
        - text: Read the plan
          link: /plan.html
          theme: alt
          icon: mdi:map

  - type: features
    title: What it is for
    features:
      - title: No API keys
        icon: mdi:key-remove
        details: Every request carries a token from your identity provider. Groups in the token decide about models and budgets.
      - title: Proof before prompts
        icon: mdi:shield-check
        details: A model that needs zero data retention is only called while the provider's own API confirms it. Without proof, nothing is sent.
      - title: Budgets per person
        icon: mdi:cash-clock
        details: Limits by hour, week or session, for all models or for one. A request over the limit is refused before it costs anything.
      - title: Failover for running sessions
        icon: mdi:swap-horizontal
        details: Encrypted reasoning can't move between providers. The gateway converts what the next provider can't read, so the session goes on.
---
