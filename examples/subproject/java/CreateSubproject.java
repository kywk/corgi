import com.whippet.corgi.sdk.*;
import java.net.URI;
import java.time.Duration;
import java.util.List;
import java.util.UUID;

class CreateSubproject {
    public static void main(String[] args) throws InterruptedException {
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
            System.out.println(created.id());
        } catch (CorgiApiException e) {
            System.err.println("Subproject request failed (HTTP " + e.getStatusCode() + ", " + e.getCode() + ")");
            System.exit(1);
        }
    }
}
