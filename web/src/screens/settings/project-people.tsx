import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, type Project, type ProjectMember, type Workspace } from "../../api/client";
import { projectMembersQuery, useEveryone } from "../../api/queries";
import { closedAccount } from "../../cloud";
import { Avatar } from "../../components/avatar";
import { Badge } from "../../components/badge";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { SelectField } from "../../components/field";
import { Modal, ModalActions } from "../../components/modal";
import { roles } from "../../roles";
import { LoadMore, useAccessCheck } from "../members/table-parts";
import { ListCard, ListMessage } from "./list-card";

type ProjectProps = { workspace: Workspace; project: Project };

/** The words for sharing with guests, and for the people of a private project. It is the same list. */
const texts = {
  workspace: {
    title: "Guest access",
    description: "Guests see only the projects shared with them.",
    add: "Share with a guest",
    remove: "Stop sharing",
    empty: "This project isn't shared with any guest.",
    modal: "They see this project and what is in it from now on, and nothing else.",
    nobody: "There is no guest to share this project with. Invite someone as a guest first.",
    who: "Guest",
  },
  private: {
    title: "Members",
    description: "Only these people, owners and admins see this project.",
    add: "Add a member",
    remove: "Remove",
    empty: "Nobody was added to this project.",
    modal: "They see this project and what is in it from now on.",
    nobody: "Everyone in this workspace sees this project already.",
    who: "Member or guest",
  },
};

export function ProjectPeople({ workspace, project }: ProjectProps) {
  const queryClient = useQueryClient();
  const text = texts[project.visibility];
  const query = useInfiniteQuery(projectMembersQuery(workspace.slug, project.id, project.visibility === "private" ? "" : "guest"));
  const people = query.data?.pages.flatMap((page) => page.items) ?? [];
  const [adding, setAdding] = useState(false);
  const remove = useMutation({
    mutationFn: (person: ProjectMember) =>
      api.DELETE("/api/v1/workspaces/{slug}/projects/{project}/members/{user_id}", {
        params: { path: { slug: workspace.slug, project: project.id, user_id: person.user_id } },
      }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["workspaces", "project", workspace.slug, project.id, "members"] }),
  });
  useAccessCheck(query.error);

  return (
    <ListCard
      id="people"
      title={text.title}
      description={text.description}
      action={
        <Button variant="outline" size="small" onClick={() => setAdding(true)}>
          {text.add}
        </Button>
      }
    >
      {query.isError && (
        <ListMessage>
          <Alert title="Couldn't load the people">{query.error.message}</Alert>
        </ListMessage>
      )}
      {remove.isError && (
        <ListMessage>
          <Alert title={`Couldn't remove ${remove.variables.name}`}>{remove.error.message}</Alert>
        </ListMessage>
      )}
      {query.isSuccess && people.length === 0 && <ListMessage>{text.empty}</ListMessage>}
      <ul>
        {people.map((person) => (
          <li key={person.user_id} className="flex h-14 items-center gap-2.5 border-t border-border px-[18px]">
            <Avatar id={person.user_id} name={person.name} size={24} />
            <div className="flex min-w-0 flex-1 flex-col gap-px">
              <span className="truncate text-[14px] font-medium">{person.name}</span>
              <span className="truncate text-[12px] text-muted-foreground">{person.email || closedAccount}</span>
            </div>
            {project.visibility === "private" && (person.is_lead ? <Badge>Lead</Badge> : person.role === "guest" && <Badge tone="warning">External</Badge>)}
            {!person.is_lead && (
              <Button
                variant="destructiveGhost"
                size="small"
                aria-label={`${text.remove}: ${person.name}`}
                loading={remove.isPending && remove.variables === person}
                onClick={() => remove.mutate(person)}
              >
                {text.remove}
              </Button>
            )}
          </li>
        ))}
      </ul>
      {query.hasNextPage && (
        <div className="flex justify-center border-t border-border py-2">
          <LoadMore query={query} />
        </div>
      )}
      {adding && <AddModal workspace={workspace} project={project} present={people} onClose={() => setAdding(false)} />}
    </ListCard>
  );
}

function AddModal({ workspace, project, present, onClose }: ProjectProps & { present: ProjectMember[]; onClose: () => void }) {
  const queryClient = useQueryClient();
  const text = texts[project.visibility];
  const { members, error, isComplete } = useEveryone(workspace.slug);
  const [chosen, setChosen] = useState("");
  const added = new Set(present.map((person) => person.user_id));
  // Everyone else sees the project because of their role.
  const choices = members.filter(({ user_id, email, role }) => email && !added.has(user_id) && (role === "guest" || (role === "member" && project.visibility === "private")));
  // Someone else may have changed who can be chosen.
  const value = choices.some(({ user_id }) => user_id === chosen) ? chosen : "";
  const add = useMutation({
    mutationFn: () =>
      api.PUT("/api/v1/workspaces/{slug}/projects/{project}/members/{user_id}", {
        params: { path: { slug: workspace.slug, project: project.id, user_id: value } },
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["workspaces", "project", workspace.slug, project.id, "members"] });
      onClose();
    },
    // Their role may have changed, or they left.
    onError: () => queryClient.invalidateQueries({ queryKey: ["workspaces", "members", workspace.slug] }),
  });
  const problem = add.error ?? error;
  return (
    <Modal compact title={text.add} description={text.modal} onClose={onClose}>
      <form
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          add.mutate();
        }}
        className="flex flex-col gap-5"
      >
        {problem && <Alert title={add.error ? "Nobody was added" : "Couldn't load the members"}>{problem.message}</Alert>}
        <SelectField
          label={text.who}
          value={value}
          disabled={choices.length === 0}
          help={isComplete && choices.length === 0 && text.nobody}
          onChange={(event) => setChosen(event.target.value)}
        >
          <option value="">Choose someone</option>
          {choices.map((person) => (
            <option key={person.user_id} value={person.user_id}>
              {`${person.name} (${person.email}) · ${roles[person.role].name}`}
            </option>
          ))}
        </SelectField>
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" disabled={value === ""} loading={add.isPending}>
            {project.visibility === "private" ? "Add" : "Share"}
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}
