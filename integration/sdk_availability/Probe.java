import com.whippet.corgi.sdk.*;
import java.io.*;
import java.nio.file.Path;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;

public class Probe {
    public static void main(String[] args) throws Exception {
        var in = new BufferedReader(new InputStreamReader(System.in));
        var project = new Corgi.Project(new ManifestInput.File(Path.of(args[1])),
                Corgi.Source.MANIFEST, Corgi.Registration.VERIFY_ONLY)
                .withDispatch(Corgi.Dispatch.ALLOW_QUEUE);
        var options = new Corgi.Options(args[0], in.readLine(), project);
        var recovered = new AtomicBoolean();
        try (var client = Corgi.connect(options);
             var subscription = client.subscribe(e -> {
                 if (e.type().equals("connectionChanged") && e.before() != null
                         && e.before().connection() == Status.Connection.DEGRADED
                         && e.after().connection() == Status.Connection.CONNECTED) recovered.set(true);
             })) {
            String lastContext = null;
            for (String line; (line = in.readLine()) != null;) {
                String[] f = line.split(" ");
                var a = client.agent(f[1]);
                switch (f[0]) {
                    case "status" -> {
                        var s = a.status();
                        System.out.printf("%s %b %s %b %b %s@%d %s%n", s.connection(), s.enabled(),
                                s.online(), s.available(), s.ready(), s.bindingId() == null ? "" : s.bindingId(),
                                s.bindingRevision() == null ? 0 : s.bindingRevision(), s.registration());
                    }
                    case "recovered" -> System.out.println(recovered.get());
                    case "reason" -> System.out.println(client.status().items().get(0).reason());
                    case "send", "follow" -> {
                        var req = SendMessageRequest.ofData(Map.of("note_id", "welcome"));
                        req.getMessage().setMessageId(f[2]);
                        if (f[0].equals("follow")) req.getMessage().setContextId(lastContext);
                        try {
                            var task = a.sendMessage(req).getTask();
                            lastContext = task.getContextId();
                            System.out.println("task " + task.getId());
                        } catch (AgentUnavailableException | ProjectUnavailableException e) {
                            System.out.println("blocked");
                        } catch (CorgiApiException e) {
                            System.out.println("HTTP " + e.getStatusCode() + " " + e.getCode());
                        }
                    }
                }
            }
        }
    }
}
