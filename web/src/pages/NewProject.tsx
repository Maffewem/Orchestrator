import { useNavigate } from "react-router";
import { api } from "../api";
import { useCrumbs } from "../components/Layout";
import { Card, PageHeader } from "../components/ui";
import { Empty } from "../components/ui";
import { useCan } from "../components/auth";
import { notify } from "../components/dialogs";
import ProjectForm from "./ProjectForm";

export default function NewProjectPage() {
  useCrumbs([{ label: "Projects", to: "/projects" }, { label: "Create project" }]);
  const nav = useNavigate();
  if (!useCan("operator")) return <Empty title="Not allowed">Your role cannot create projects.</Empty>;
  return (
    <div>
      <PageHeader title="Create a project" back={{ to: "/projects", label: "Back to projects" }} />
      <Card className="p-6">
        <ProjectForm
          submitLabel="Save and deploy"
          onSubmit={async (input, previews) => {
            const p = await api.createProject(input);
            if (previews?.enabled) await api.setPreviewSettings(p.id, previews).catch((e) => notify(`Previews couldn't be turned on: ${e instanceof Error ? e.message : String(e)}`));
            try {
              const d = await api.deployProject(p.id);
              nav(`/deployments/${d.id}`);
            } catch (e) {
              notify(`${p.name} was created, but its first deployment couldn't start: ${e instanceof Error ? e.message : String(e)}`);
              nav(`/projects/${p.id}`);
            }
          }}
        />
      </Card>
    </div>
  );
}
