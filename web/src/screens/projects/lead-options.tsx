import type { Project, Workspace } from "../../api/client";
import { useEveryone } from "../../api/queries";

/** Everyone who can lead a project. The current choice is there before the others have loaded. */
export function LeadOptions({ workspace, current }: { workspace: Workspace; current: Project["lead"] }) {
  const { members } = useEveryone(workspace.slug);
  const people: { user_id: string; name: string }[] = members.filter((member) => member.role !== "guest");
  if (current && !people.some((person) => person.user_id === current.user_id)) people.unshift(current);
  return (
    <>
      <option value="">No lead</option>
      {people.map((person) => (
        <option key={person.user_id} value={person.user_id}>
          {person.name}
        </option>
      ))}
    </>
  );
}
