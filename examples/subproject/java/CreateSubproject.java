import com.whippet.corgi.sdk.*;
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

    public static void main(String[] args) throws InterruptedException, IOException {
        String endpoint = System.getenv("CORGI_ENDPOINT");
        String parent = System.getenv("CORGI_PARENT");
        String external = System.getenv("CORGI_EXTERNAL_ID");
        String host = URI.create(endpoint).getHost();
        boolean loopback = "localhost".equalsIgnoreCase(host) || "127.0.0.1".equals(host) || "[::1]".equals(host);
        var options = new Corgi.Options(endpoint, System.getenv("CORGI_API_KEY"), List.of(parent))
                .allowInsecureHttp(loopback);
        try (var client = Corgi.connect(options)) {
            var project = client.project(parent);
            if (!project.waitUntilAvailable(Duration.ofSeconds(15)))
                throw new IllegalStateException("Parent unavailable");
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
            System.err.println("Subproject request failed (HTTP " + e.getStatusCode() + ", " + e.getCode() + ")");
            System.exit(1);
        }
    }
}
