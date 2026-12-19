import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { ChevronRight, FolderKanban, Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { api, ApiError } from "@/lib/api";
import { useSession } from "@/lib/session";
import {
  getProjectAccent,
  getProjectColorKey,
  ProjectColorPicker,
  setProjectColor,
} from "@/lib/project-colors";
import { PageHeader } from "@/components/app-shell";
import { Card, CardContent } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label, Textarea } from "@/components/ui/input";
import { EmptyState } from "@/components/ui/badge";
import { ConfirmDialog, Modal } from "@/components/ui/modal";
import { cn } from "@/lib/utils";
import type { Project } from "@/lib/types";
import { createFileRoute } from "@tanstack/react-router";

export function ProjectsPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { user } = useSession();
  const isAdmin = user?.role === "admin";
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [color, setColor] = useState("violet");
  const [editTarget, setEditTarget] = useState<Project | null>(null);
  const [editName, setEditName] = useState("");
  const [editDescription, setEditDescription] = useState("");
  const [editColor, setEditColor] = useState("violet");
  const [deleteTarget, setDeleteTarget] = useState<Project | null>(null);
  const [, setColorVersion] = useState(0);

  const projects = useQuery({
    queryKey: ["projects"],
    queryFn: () => api.get<Project[]>("/projects"),
  });

  const create = useMutation({
    mutationFn: () => api.post<Project>("/projects", { name, description }),
    onSuccess: async (project) => {
      setProjectColor(project.id, color);
      setColorVersion((v) => v + 1);
      await queryClient.invalidateQueries({ queryKey: ["projects"] });
      setOpen(false);
      setName("");
      setDescription("");
      setColor("violet");
      return navigate({ to: "/projects/$projectId", params: { projectId: project.id } });
    },
  });

  const update = useMutation({
    mutationFn: ({ id, name, description }: { id: string; name: string; description: string }) =>
      api.put(`/projects/${id}`, { name: name.trim(), description: description.trim() }),
    onSuccess: async (_data, vars) => {
      setProjectColor(vars.id, editColor);
      setColorVersion((v) => v + 1);
      toast.success("Project updated");
      setEditTarget(null);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["projects"] }),
        queryClient.invalidateQueries({ queryKey: ["projects", vars.id] }),
      ]);
    },
    onError: (error) =>
      toast.error(error instanceof ApiError ? error.message : "Could not update the project"),
  });

  const nameTaken =
    name.trim() !== "" &&
    (projects.data ?? []).some(
      (project) => project.name.trim().toLowerCase() === name.trim().toLowerCase(),
    );

  const editNameTaken =
    editTarget !== null &&
    editName.trim() !== "" &&
    (projects.data ?? []).some(
      (project) =>
        project.id !== editTarget.id &&
        project.name.trim().toLowerCase() === editName.trim().toLowerCase(),
    );

  const remove = useMutation({
    mutationFn: (id: string) => api.delete(`/projects/${id}`),
    onSuccess: async () => {
      setDeleteTarget(null);
      toast.success("Project deleted");
      await queryClient.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (error) =>
      toast.error(error instanceof ApiError ? error.message : "Could not delete the project"),
  });

  return (
    <>
      <PageHeader
        title="Projects"
        description="Group environments, applications and databases by product."
        actions={
          isAdmin ? (
            <Button variant="primary" onClick={() => setOpen(true)}>
              <Plus className="h-4 w-4" />
              New project
            </Button>
          ) : undefined
        }
      />

      {(projects.data?.length ?? 0) === 0 ? (
        <Card>
          <EmptyState
            icon={<FolderKanban className="h-5 w-5" />}
            title="No projects yet"
            description={
              isAdmin
                ? "A project holds one or more environments. Create one, then add an application or a database."
                : "No projects are available yet. An administrator can create one."
            }
            action={
              isAdmin ? (
                <Button variant="primary" onClick={() => setOpen(true)}>
                  Create your first project
                </Button>
              ) : undefined
            }
          />
        </Card>
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {(projects.data ?? []).map((project) => {
            const accent = getProjectAccent(project.id, project.name);
            return (
              <Link
                key={project.id}
                to="/projects/$projectId"
                params={{ projectId: project.id }}
                className="group"
              >
                <Card
                  className={cn(
                    "card-lift-hover relative h-full overflow-hidden transition-[border-color,box-shadow,transform] duration-150 group-hover:-translate-y-px",
                    accent.card,
                  )}
                >
                  <div className={cn("h-1 w-full bg-gradient-to-r", accent.bar)} />
                  <CardContent className="flex h-full flex-col p-4">
                    <div className="flex items-start justify-between gap-2">
                      <div
                        className={cn(
                          "flex h-9 w-9 items-center justify-center rounded-xl border text-[11.5px] font-bold tracking-tight",
                          accent.badge,
                        )}
                      >
                        {project.name.slice(0, 2).toUpperCase()}
                      </div>
                      <span className="flex items-center gap-0.5">
                        {isAdmin && (
                          <>
                            <button
                              type="button"
                              title="Edit project"
                              aria-label={`Edit project ${project.name}`}
                              className="cursor-pointer rounded-md p-1.5 text-faint transition-colors hover:bg-subtle hover:text-ink"
                              onClick={(event) => {
                                event.preventDefault();
                                event.stopPropagation();
                                setEditTarget(project);
                                setEditName(project.name);
                                setEditDescription(project.description ?? "");
                                setEditColor(getProjectColorKey(project.id, project.name));
                              }}
                            >
                              <Pencil className="h-3.5 w-3.5" />
                            </button>
                            <button
                              type="button"
                              title="Delete project"
                              aria-label={`Delete project ${project.name}`}
                              className="cursor-pointer rounded-md p-1.5 text-faint transition-colors hover:bg-danger/10 hover:text-danger"
                              onClick={(event) => {
                                event.preventDefault();
                                event.stopPropagation();
                                setDeleteTarget(project);
                              }}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </button>
                          </>
                        )}
                        <ChevronRight className="ml-0.5 h-4 w-4 text-faint transition-transform group-hover:translate-x-0.5 group-hover:text-ink" />
                      </span>
                    </div>
                    <div className="mt-3.5 text-[14.5px] font-semibold tracking-tight text-ink">
                      {project.name}
                    </div>
                    <div className="mt-1 line-clamp-2 flex-1 text-[12px] leading-relaxed text-muted">
                      {project.description || "No description"}
                    </div>
                    <div className="mt-3.5 flex items-center justify-between border-t border-line/45 pt-2.5 text-[10.5px] text-faint">
                      <span>Created {new Date(project.createdAt).toLocaleDateString()}</span>
                      <span className="font-medium text-brand opacity-0 transition-opacity group-hover:opacity-100">
                        Open →
                      </span>
                    </div>
                  </CardContent>
                </Card>
              </Link>
            );
          })}
        </div>
      )}

      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title="New project"
        description="Every project starts with a production environment."
        icon={<FolderKanban className="h-4 w-4" />}
        footer={
          <>
            <Button variant="ghost" onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={!name.trim() || nameTaken || create.isPending}
              onClick={() => create.mutate()}
            >
              Create project
            </Button>
          </>
        }
      >
        <div className="space-y-3.5">
          <div>
            <Label htmlFor="project-name">Name</Label>
            <Input
              id="project-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder="Acme storefront"
              autoFocus
            />
            {nameTaken && (
              <p className="mt-1 text-[11px] text-danger">
                A project with this name already exists.
              </p>
            )}
          </div>
          <div>
            <Label htmlFor="project-description">Description</Label>
            <Textarea
              id="project-description"
              rows={2}
              value={description}
              onChange={(event) => setDescription(event.target.value)}
              placeholder="Customer facing storefront and API"
              className="font-sans text-[13px]"
            />
          </div>
          <div>
            <Label>Card color</Label>
            <ProjectColorPicker value={color} onChange={setColor} />
          </div>
          {create.isError && (
            <p className="text-[11px] text-danger">{String(create.error)}</p>
          )}
        </div>
      </Modal>

      <Modal
        open={editTarget !== null}
        onClose={() => setEditTarget(null)}
        title="Edit project"
        description="Update the project name, description, and card color."
        icon={<Pencil className="h-4 w-4" />}
        footer={
          <>
            <Button variant="ghost" onClick={() => setEditTarget(null)} disabled={update.isPending}>
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={!editName.trim() || editNameTaken || update.isPending}
              onClick={() =>
                editTarget &&
                update.mutate({ id: editTarget.id, name: editName, description: editDescription })
              }
            >
              {update.isPending ? "Saving…" : "Save changes"}
            </Button>
          </>
        }
      >
        <div className="space-y-3.5">
          <div>
            <Label htmlFor="edit-project-name">Name</Label>
            <Input
              id="edit-project-name"
              value={editName}
              onChange={(event) => setEditName(event.target.value)}
              placeholder="Project name"
              autoFocus
            />
            {editNameTaken && (
              <p className="mt-1 text-[11px] text-danger">
                A project with this name already exists.
              </p>
            )}
          </div>
          <div>
            <Label htmlFor="edit-project-description">Description</Label>
            <Textarea
              id="edit-project-description"
              rows={3}
              value={editDescription}
              onChange={(event) => setEditDescription(event.target.value)}
              placeholder="What lives inside this project?"
              className="font-sans text-[13px]"
            />
          </div>
          <div>
            <Label>Card color</Label>
            <ProjectColorPicker value={editColor} onChange={setEditColor} />
          </div>
        </div>
      </Modal>

      <ConfirmDialog
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => deleteTarget && remove.mutate(deleteTarget.id)}
        title="Delete project"
        description="Delete all applications, databases, S3 storages, and services inside this project before deleting the project itself."
        confirmLabel={remove.isPending ? "Deleting…" : "Delete project"}
        requireText={deleteTarget?.name ?? ""}
        requirePassword
        loading={remove.isPending}
      />
    </>
  );
}

export const Route = createFileRoute("/projects/")({
  component: ProjectsPage,
});
