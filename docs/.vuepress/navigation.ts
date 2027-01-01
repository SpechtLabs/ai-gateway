import { existsSync, readdirSync, statSync } from "node:fs";
import { join, relative } from "node:path";

// The site follows Diátaxis: tutorials in `getting-started`, how-to guides in
// `guides`, explanation in `understanding` and reference in `reference`. The
// navigation is written by hand, because the order of the pages says how to
// read them. A page that is in no group fails the build, see `missing`.

interface Item {
  text: string;
  link: string;
  icon: string;
}

interface Group {
  text: string;
  icon: string;
  items: Item[];
}

interface Section {
  text: string;
  icon: string;
  // The directory of the section, with a slash on both sides.
  prefix: string;
  groups: Group[];
}

const page = (text: string, link: string, icon: string): Item => ({ text, link, icon });

export const sections: Section[] = [
  {
    text: "Getting started",
    icon: "mdi:rocket-launch",
    prefix: "/getting-started/",
    groups: [
      {
        text: "Start here",
        icon: "mdi:rocket-launch",
        items: [
          page("What ai-gateway is", "overview", "mdi:eye"),
          page("Run it on your laptop", "quickstart", "mdi:laptop"),
        ],
      },
      {
        text: "Step by step",
        icon: "mdi:stairs",
        items: [
          page("1. Write your first configuration", "first-configuration", "mdi:file-cog"),
          page("2. Write your first rule", "first-rule", "mdi:gavel"),
          page("3. Connect a coding agent", "connect-a-coding-agent", "mdi:connection"),
        ],
      },
    ],
  },
  {
    text: "Guides",
    icon: "mdi:compass",
    prefix: "/guides/",
    groups: [
      {
        text: "Use the gateway",
        icon: "mdi:account",
        items: [
          page("Connect your coding agents", "use/connect", "mdi:connection"),
          page("Sign in without a browser or a keychain", "use/headless", "mdi:console"),
          page("Let a server sign in with its own key", "use/own-key", "mdi:key-chain"),
          page("Show your budget in the status line", "use/status-line", "mdi:cash-clock"),
          page("Find out why a request was refused", "use/refused-request", "mdi:help-circle-outline"),
          page("Use MCP servers through the gateway", "use/mcp", "mdi:tools"),
        ],
      },
      {
        text: "Configure",
        icon: "mdi:file-cog",
        items: [
          page("Add providers and models", "configure/providers-and-models", "mdi:cloud-plus-outline"),
          page("Give groups models and budgets", "configure/groups-and-budgets", "mdi:account-group"),
          page("Keep data where it has to stay", "configure/data-rules", "mdi:shield-lock"),
          page("See what a change does before it ships", "configure/preview-a-change", "mdi:compare"),
        ],
      },
      {
        text: "Write policies",
        icon: "mdi:gavel",
        items: [
          page("Lay out the policy tree", "policies/layout", "mdi:file-tree-outline"),
          page("Grant models and MCP servers", "policies/access", "mdi:account-key"),
          page("Route a model with failover and a quota share", "policies/routing", "mdi:routes"),
          page("Publish a short name or retire a model", "policies/names", "mdi:tag-outline"),
          page("Require zero retention or residency", "policies/retention", "mdi:shield-check"),
          page("Allow a format pair and drop a parameter", "policies/translation", "mdi:swap-horizontal"),
          page("Give a group a higher budget", "policies/budgets", "mdi:cash-lock"),
          page("Screen requests and secrets", "policies/screening", "mdi:key-alert"),
          page("Check, test and explain rules", "policies/test", "mdi:test-tube"),
          page("Publish a change to the rules", "policies/publish", "mdi:publish"),
        ],
      },
      {
        text: "MCP servers",
        icon: "mdi:tools",
        items: [
          page("Add an MCP server", "mcp/add-a-server", "mdi:server-plus"),
          page("Approve a server's tools", "mcp/approve-tools", "mdi:check-decagram-outline"),
          page("Let people sign in to a server as themselves", "mcp/sign-in", "mdi:account-key"),
          page("Decide who may use a server and its tools", "mcp/rules", "mdi:gavel"),
          page("See what was called and stop it", "mcp/audit", "mdi:clipboard-text-search-outline"),
          page("Try the MCP gateway locally", "mcp/try-locally", "mdi:laptop"),
        ],
      },
      {
        text: "Deploy",
        icon: "mdi:cloud-upload-outline",
        items: [
          page("Deploy on Google Cloud", "deploy/google-cloud", "mdi:google-cloud"),
          page("Run database migrations", "deploy/database-migrations", "mdi:database-arrow-up"),
          page("Provision users and groups with Entra", "deploy/entra", "mdi:account-multiple-plus"),
          page("Sign in to Anthropic without an API key", "deploy/anthropic-workload-identity", "mdi:key-remove"),
          page("Roll out a new version", "deploy/rollout", "mdi:source-branch-sync"),
          page("Run a trial beside your gateway", "deploy/trial", "mdi:source-branch"),
          page("Move over from LiteLLM", "deploy/migrate-from-litellm", "mdi:swap-horizontal-bold"),
          page("Go live", "deploy/go-live", "mdi:flag-checkered"),
        ],
      },
      {
        text: "Operate",
        icon: "mdi:heart-pulse",
        items: [
          page("Watch the gateway", "operate/observe", "mdi:chart-timeline-variant"),
          page("Respond to an alert or an outage", "operate/respond", "mdi:alarm-light-outline"),
          page("Replace the sealing key and test a restore", "operate/maintain", "mdi:key-change"),
          page("Troubleshooting", "operate/troubleshooting", "mdi:stethoscope"),
        ],
      },
      {
        text: "Develop",
        icon: "mdi:code-braces",
        items: [page("Work on the local stack", "develop/local-stack", "mdi:laptop")],
      },
    ],
  },
  {
    text: "Understanding",
    icon: "mdi:lightbulb",
    prefix: "/understanding/",
    groups: [
      {
        text: "The design",
        icon: "mdi:compass-rose",
        items: [
          page("Design goals", "design-goals", "mdi:compass-rose"),
          page("The parts and what each one does", "architecture", "mdi:sitemap-outline"),
          page("How a request travels", "request-path", "mdi:transit-connection-variant"),
        ],
      },
      {
        text: "Who may do what",
        icon: "mdi:account-key",
        items: [
          page("Sign-in without API keys", "sign-in", "mdi:key-remove"),
          page("Users and groups", "users-and-groups", "mdi:account-group"),
          page("Rules and inventory", "policies", "mdi:gavel"),
          page("How budgets are counted", "budgets", "mdi:cash-clock"),
        ],
      },
      {
        text: "Between client and provider",
        icon: "mdi:swap-horizontal",
        items: [
          page("Translating between API formats", "translation", "mdi:translate"),
          page("How failover keeps a session alive", "failover", "mdi:swap-horizontal"),
          page("How web search works everywhere", "web-search", "mdi:magnify"),
          page("How the MCP gateway works", "mcp-gateway", "mdi:tools"),
        ],
      },
      {
        text: "Data",
        icon: "mdi:database",
        items: [
          page("What is logged and what never is", "data", "mdi:shield-lock"),
          page("The database", "database", "mdi:database"),
        ],
      },
    ],
  },
  {
    text: "Reference",
    icon: "mdi:book",
    prefix: "/reference/",
    groups: [
      {
        text: "The gateway",
        icon: "mdi:book",
        items: [
          page("Compatibility", "compatibility", "mdi:check-decagram"),
          page("Configuration", "configuration", "mdi:file-cog"),
          page("Commands", "commands", "mdi:console"),
          page("Metrics and settings", "metrics-and-settings", "mdi:gauge"),
        ],
      },
      {
        text: "APIs",
        icon: "mdi:api",
        items: [
          page("API", "api", "mdi:api"),
          page("API explorer", "api-explorer", "mdi:api"),
          page("Error codes", "errors", "mdi:alert-circle-outline"),
          page("Trace codes", "trace-codes", "mdi:map-marker-path"),
        ],
      },
      {
        text: "Policies",
        icon: "mdi:gavel",
        items: [
          page("Policies", "policies/", "mdi:gavel"),
          page("GatewayAccess", "policies/gateway-access", "mdi:account-key"),
          page("GatewayModel", "policies/gateway-model", "mdi:routes"),
          page("GatewayTranslation", "policies/gateway-translation", "mdi:swap-horizontal"),
          page("GatewayBudget", "policies/gateway-budget", "mdi:cash-lock"),
          page("GatewayRequest", "policies/gateway-request", "mdi:shield-check"),
          page("SecretFinding", "policies/secret-finding", "mdi:key-alert"),
          page("GatewayTool", "policies/gateway-tool", "mdi:tools"),
          page("GatewayServerRoute", "policies/gateway-server-route", "mdi:server-security"),
        ],
      },
      {
        text: "Clients and MCP",
        icon: "mdi:connection",
        items: [
          page("What setup writes", "client-setup", "mdi:file-document-edit-outline"),
          page("MCP log and trace fields", "mcp", "mdi:clipboard-text-outline"),
        ],
      },
    ],
  },
  {
    text: "Project",
    icon: "mdi:dots-horizontal",
    prefix: "/project/",
    groups: [
      {
        text: "Project",
        icon: "mdi:dots-horizontal",
        items: [
          page("Roadmap", "roadmap", "mdi:map"),
          page("Design decisions", "design", "mdi:drawing"),
          page("Design of the MCP gateway", "design-mcp", "mdi:connection"),
          page("Design of policies and pipelines", "design-policies", "mdi:pipe"),
        ],
      },
    ],
  },
];

const href = (section: Section, item: Item) => `${section.prefix}${item.link}${item.link.endsWith("/") ? "" : ".html"}`;

// The menu at the top: one entry per section, with its groups below.
export const navbar = sections.map((section) => ({
  text: section.text,
  icon: section.icon,
  items:
    section.groups.length === 1
      ? section.groups[0].items.map((item) => ({ text: item.text, icon: item.icon, link: href(section, item) }))
      : section.groups.map((group) => ({
          text: group.text,
          items: group.items.map((item) => ({ text: item.text, icon: item.icon, link: href(section, item) })),
        })),
}));

// The sidebar shows the section the reader is in, and nothing else.
export const sidebar = Object.fromEntries(
  sections.map((section) => [
    section.prefix,
    section.groups.map((group) => ({
      text: group.text,
      icon: group.icon,
      collapsed: false,
      items: group.items.map((item) => ({ text: item.text, icon: item.icon, link: href(section, item) })),
    })),
  ]),
);

// missing returns the pages of the sections that are in no group, and the
// entries of the groups that have no page.
export function missing(docs: string): string[] {
  const listed = new Set<string>();
  const problems: string[] = [];

  for (const section of sections) {
    for (const group of section.groups) {
      for (const item of group.items) {
        const file = join(docs, section.prefix, item.link.endsWith("/") ? `${item.link}index.md` : `${item.link}.md`);
        listed.add(file);

        if (!existsSync(file)) {
          problems.push(`${relative(docs, file)} is in the navigation and does not exist`);
        }
      }
    }
  }

  const walk = (directory: string) => {
    for (const name of existsSync(directory) ? readdirSync(directory) : []) {
      const path = join(directory, name);

      if (statSync(path).isDirectory()) {
        walk(path);
      } else if (name.endsWith(".md") && !listed.has(path)) {
        problems.push(`${relative(docs, path)} is in no group of the navigation`);
      }
    }
  };

  for (const section of sections) {
    walk(join(docs, section.prefix));
  }

  return problems;
}
