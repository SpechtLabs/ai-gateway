import { Check, CircleOff, CircleX, KeyRound } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import type { ToolServer } from "@/lib/api/types.gen";
import { statusOf } from "@/lib/tools";

/** Where the person stands with an MCP server, as a word with an icon. */
export function ToolStatus({ server }: { server: ToolServer }) {
  if (server.off) {
    return (
      <Badge variant="critical" title="An administrator switched this server off">
        <CircleOff aria-hidden />
        Switched off
      </Badge>
    );
  }
  switch (statusOf(server)) {
    case "expired":
      return (
        <Badge variant="critical" title="The server no longer accepts the sign-in the gateway has for you">
          <CircleX aria-hidden />
          Sign-in ended
        </Badge>
      );
    case "not_connected":
      return (
        <Badge variant="warning" title="The server wants to know who you are">
          <KeyRound aria-hidden />
          Not connected
        </Badge>
      );
    case "connected":
      return (
        <Badge variant="good">
          <Check aria-hidden />
          Connected
        </Badge>
      );
    default:
      return (
        <Badge variant="good" title="Nobody signs in to this server themselves">
          <Check aria-hidden />
          Ready
        </Badge>
      );
  }
}
