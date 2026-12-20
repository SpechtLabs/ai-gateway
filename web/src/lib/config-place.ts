/**
 * The line of the configuration that a place such as `auth.adminGroups` or
 * `budgets.weekly` names, counted from 0. A part of the place is a key, or the
 * `name` of an entry in a list. When a part isn't there, the line of the last
 * part that is counts, and without the first part there is no line.
 */
export function lineOfPlace(yaml: string, place: string): number | undefined {
  const lines = yaml.split("\n");
  let from = 0;
  let to = lines.length;
  let above = -1;
  let found: number | undefined;

  for (const part of place.split(".")) {
    let hit: number | undefined;
    for (let index = from; index < to; index++) {
      const line = lines[index];
      const indent = indentOf(line);
      if (indent <= above && line.trim() !== "") break;
      const [, key, value = ""] = /^\s*(?:- )?(?:\{ )?([\w-]+):\s*(.*)$/.exec(line) ?? [];
      const named = key === "name" && unquoted(value.split(/[,}]/)[0]) === part;
      if (key === part || named) {
        hit = index;
        break;
      }
    }
    if (hit === undefined) return found;
    found = hit;
    above = indentOf(lines[hit]);
    from = hit + 1;
    to = lines.length;
    for (let index = from; index < lines.length; index++) {
      if (lines[index].trim() !== "" && indentOf(lines[index]) <= above) {
        to = index;
        break;
      }
    }
  }
  return found;
}

function indentOf(line: string): number {
  return line.length - line.trimStart().length;
}

function unquoted(text: string): string {
  return text.trim().replace(/^["']|["']$/g, "");
}
