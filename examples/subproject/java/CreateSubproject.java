import com.whippet.corgi.sdk.*;
import com.whippet.corgi.sdk.admin.CorgiAdminClient;
import com.whippet.corgi.sdk.admin.CorgiAdminClient.BatchItem;
import com.whippet.corgi.sdk.admin.CorgiAdminClient.BindingChange;
import com.whippet.corgi.sdk.admin.CorgiAdminClient.BindingPlan;
import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.net.URI;
import java.util.Map;
import java.time.Duration;
import java.util.List;
import java.util.UUID;

class CreateSubproject {
    private static void exchange(BufferedReader input, String line, String expected) throws IOException {
        System.out.println(line);
        System.out.flush();
        if (!expected.equals(input.readLine())) throw new IllegalStateException("Expected " + expected);
    }

    private static void verify(SubprojectClient child, Subproject created) throws InterruptedException {
        var detail = child.status();
        if (!created.id().equals(detail.id()) || detail.status() != Subproject.Status.PARTIALLY_AVAILABLE
                || detail.agents().stream().noneMatch(a -> a.name().equals("writer") && a.available())
                || detail.agents().stream().noneMatch(a -> a.name().equals("reviewer") && !a.available()))
            throw new IllegalStateException("Expected partial availability");
        try {
            child.invoke("reviewer", request());
            throw new IllegalStateException("Unconfigured reviewer accepted");
        } catch (SubprojectException e) {
            if (!"agent_not_configured".equals(e.getCode()) || e.isRetryable()
                    || !created.externalProjectId().equals(e.getExternalProjectId())
                    || !"reviewer".equals(e.getAgentName())) throw e;
        }
    }

    private static SendMessageRequest request() {
        return SendMessageRequest.ofData(Map.of("note_id", "welcome"));
    }

    private static void live(ProjectClient project, Subproject first) throws IOException, InterruptedException {
        var second = project.createSubproject(first.externalProjectId() + "-B", "結帳流程測試 B");
        if (second.status() != Subproject.Status.PENDING_CONFIGURATION || first.id().equals(second.id()))
            throw new IllegalStateException("Expected another pending subproject");
        var input = new BufferedReader(new InputStreamReader(System.in));
        exchange(input, "SP2_CREATED " + first.id() + " " + second.id(), "ENABLED");
        try (var a = project.openSubproject(first.externalProjectId());
             var b = project.openSubproject(second.externalProjectId())) {
            verify(a, first);
            verify(b, second);
            String taskA = a.invoke("writer", request()).getTask().getId();
            String taskB = b.invoke("writer", request()).getTask().getId();
            if (taskA.equals(taskB)) throw new IllegalStateException("Duplicate task");
            exchange(input, "SP2_SENT " + taskA + " " + taskB, "CLOSE");
        }
        exchange(input, "SP2_CLOSED", "EXIT");
    }

    private static Subproject.Detail availableWriter(SubprojectClient child, String id) throws InterruptedException {
        var detail = child.status();
        if (id != null && !id.equals(detail.id())
                || detail.agents().stream().noneMatch(a -> "writer".equals(a.name()) && a.available()))
            throw new IllegalStateException("Expected available writer");
        return detail;
    }

    private static void pendingWriter(SubprojectClient child, String id) throws InterruptedException {
        var detail = child.status();
        if (!id.equals(detail.id()) || detail.status() != Subproject.Status.PENDING_CONFIGURATION)
            throw new IllegalStateException("Expected pending configuration");
        try {
            child.invoke("writer", request());
            throw new IllegalStateException("Unconfigured writer accepted");
        } catch (SubprojectException e) {
            if (!"agent_not_configured".equals(e.getCode()) || e.isRetryable()
                    || !detail.externalProjectId().equals(e.getExternalProjectId())
                    || !"writer".equals(e.getAgentName())) throw e;
        }
    }

    private static void transfer(ProjectClient parent, String external) throws IOException, InterruptedException {
        var input = new BufferedReader(new InputStreamReader(System.in));
        try (var child = parent.openSubproject(external)) {
            var initial = availableWriter(child, null);
            if (initial.status() != Subproject.Status.PARTIALLY_AVAILABLE)
                throw new IllegalStateException("Expected partial availability");
            String id = initial.id();
            exchange(input, "SP4_A1 " + id + " " + child.invoke("writer", request()).getTask().getId(), "PENDING");
            availableWriter(child, id);
            exchange(input, "SP4_PENDING", "B2");
            pendingWriter(child, id);
            exchange(input, "SP4_B2", "ENABLE");
            availableWriter(child, id);
            exchange(input, "SP4_SENT " + child.invoke("writer", request()).getTask().getId(), "A3");
            pendingWriter(child, id);
            exchange(input, "SP4_A3", "ENABLE");
            availableWriter(child, id);
            exchange(input, "SP4_RETURN " + child.invoke("writer", request()).getTask().getId(), "CLOSE");
        }
        System.out.println("SP4_CLOSED");
        System.out.flush();
    }

    private static void check(boolean ok) {
        if (!ok) throw new IllegalStateException("Unexpected SP3 result");
    }

    private static BatchItem writer(Subproject child, String suffix) {
        var change = new BindingChange("writer", System.getenv("CORGI_PUBLICATION_" + suffix),
                Long.parseLong(System.getenv("CORGI_REVISION_" + suffix)), true);
        return new BatchItem(new BindingPlan(child.id(), child.revision(), List.of(change)), true);
    }

    private static void governance(ProjectClient parent, String external) {
        String ws = System.getenv("CORGI_WORKSPACE");
        String endpoint = System.getenv("CORGI_ADMIN_ENDPOINT");
        var admin = CorgiAdminClient.builder().baseUrl(endpoint).allowInsecureHttp(loopback(endpoint))
                .tokenProvider(new StaticTokenProvider(System.getenv("CORGI_ADMIN_TOKEN"))).build();
        String other = external + "-B";
        var rows = parent.subprojectStatuses(List.of(external, "missing", other, external));
        var a = rows.get(0).subproject();
        var b = rows.get(2).subproject();
        check(a != null && b != null && !a.id().equals(b.id()) && a.equals(rows.get(3).subproject())
                && a.revision() == 1 && b.revision() == 1 && a.status() == Subproject.Status.PENDING_CONFIGURATION
                && b.status() == Subproject.Status.PENDING_CONFIGURATION
                && "project_inaccessible".equals(rows.get(1).error().code()));
        var grant = admin.listSubprojectAccess(ws, a.id()).stream()
                .filter(g -> g.derived() && a.id().equals(g.projectId()) && ws.equals(g.sourceWorkspaceId())
                        && parent.plan().orElseThrow().project().accessClient().equals(g.accessClient()))
                .findFirst().orElseThrow();
        var updated = admin.updateSubprojectAccess(ws, a.id(), grant.grantId(),
                new CorgiAdminClient.UpdateGrant(grant.revision(), false, false, true, true, "Review"));
        check(updated.revision() == grant.revision() + 1 && updated.rename() && updated.archive()
                && !updated.independent() && !updated.denied());
        var reviewed = parent.renameSubproject(a.id(), "Reviewed", a.revision());
        check(reviewed.revision() == 2 && "Reviewed".equals(reviewed.name()));
        var items = List.of(writer(reviewed, "A"), writer(b, "B"));
        var preview = admin.previewSubprojectBindingBatch(ws, items);
        check(preview.results().stream().allMatch(row -> row.result() != null));
        var applied = admin.applySubprojectBindingBatch(ws, items, preview);
        check(applied.results().stream().allMatch(row -> row.result() != null && row.result().activated()));
        var archived = parent.archiveSubproject(a.id(), "Complete", applied.results().get(0).result().revision());
        check(archived.status() == Subproject.Status.ARCHIVED);
        var after = parent.subprojectStatuses(List.of(external, other));
        check(a.id().equals(after.get(0).subproject().id()) && after.get(0).subproject().status() == Subproject.Status.ARCHIVED
                && b.id().equals(after.get(1).subproject().id()) && after.get(1).subproject().status() != Subproject.Status.ARCHIVED);
        System.out.println("SP3_OK " + a.id() + " " + b.id());
    }

    private static boolean loopback(String endpoint) {
        String host = URI.create(endpoint).getHost();
        return "localhost".equalsIgnoreCase(host) || "127.0.0.1".equals(host) || "[::1]".equals(host);
    }

    public static void main(String[] args) throws InterruptedException, IOException {
        try {
            run();
        } catch (RuntimeException e) {
            if ("1".equals(System.getenv("CORGI_SP4_LIVE"))) {
                System.err.println("SP4 check failed");
                System.exit(1);
            }
            if (!"1".equals(System.getenv("CORGI_SP3_LIVE"))) throw e;
            System.err.println("SP3 check failed");
            System.exit(1);
        }
    }

    private static void run() throws InterruptedException, IOException {
        String endpoint = System.getenv("CORGI_ENDPOINT");
        String parent = System.getenv("CORGI_PARENT");
        String external = System.getenv("CORGI_EXTERNAL_ID");
        boolean sp4 = "1".equals(System.getenv("CORGI_SP4_LIVE"));
        boolean sp3 = !sp4 && "1".equals(System.getenv("CORGI_SP3_LIVE"));
        var options = new Corgi.Options(endpoint, System.getenv("CORGI_API_KEY"), List.of(parent))
                .allowInsecureHttp(loopback(endpoint)).automaticHeartbeat(!sp3);
        try (var client = Corgi.connect(options)) {
            var project = client.project(parent);
            if (!project.waitUntilAvailable(Duration.ofSeconds(15)))
                throw new IllegalStateException("Parent unavailable");
            if (sp4) {
                transfer(project, external);
                return;
            }
            if (sp3) {
                governance(project, external);
                return;
            }
            String key = UUID.randomUUID().toString();
            String name = "結帳流程測試";
            var created = project.createSubproject(external, name, key);
            var replay = project.createSubproject(external, name, key);
            var found = project.subproject(external).orElseThrow();
            var detail = project.getSubproject(found.id());
            for (var item : List.of(created, replay, found)) {
                if (!item.id().equals(detail.id()) || item.status() != Subproject.Status.PENDING_CONFIGURATION)
                    throw new IllegalStateException("Unexpected subproject ID or status");
            }
            if (!external.equals(detail.externalProjectId()) || detail.status() != Subproject.Status.PENDING_CONFIGURATION)
                throw new IllegalStateException("Unexpected subproject detail");
            if ("1".equals(System.getenv("CORGI_SP2_LIVE"))) live(project, created);
            else System.out.println(created.id());
        } catch (CorgiApiException e) {
            if (sp3 || sp4) throw e;
            System.err.println("Subproject request failed (HTTP " + e.getStatusCode() + ", " + e.getCode() + ")");
            System.exit(1);
        }
    }
}
