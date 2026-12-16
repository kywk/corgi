import com.whippet.corgi.sdk.*;
import java.nio.file.Path;
import java.time.Duration;
import java.util.Map;

class RegistrationDemo {
    public static void main(String[] args) {
        try {
            if (args.length != 2 && !(args.length == 3 && args[0].equals("status"))) throw new IllegalArgumentException();
            run(args[0], new ManifestInput.File(Path.of(args[1])), args.length == 3 ? args[2] : null);
        } catch (Exception e) {
            System.err.println(e instanceof CorgiApiException api ? api.getCode() : "操作未完成");
            System.exit(1);
        }
    }

    static void run(String mode, ManifestInput input, String next) throws Exception {
        if (mode.equals("validate")) {
            System.out.println(Corgi.validate(input).manifestHash());
            return;
        }
        var project = new Corgi.Project(input, Corgi.Source.MANIFEST,
                mode.equals("register") ? Corgi.Registration.AUTO : Corgi.Registration.VERIFY_ONLY);
        var opts = new Corgi.Options(System.getenv("CORGI_ENDPOINT"), System.getenv("CORGI_API_KEY"), project);
        switch (mode) {
            case "plan" -> {
                for (var h : Corgi.plan(opts).projects()) {
                    var p = h.project();
                    System.out.printf("%s %s %d%n", p.id(), p.accessClient(), p.missing().size());
                    for (var a : p.agents())
                        System.out.printf("%s %s %s%n", a.name(), a.registration(), a.reason());
                }
            }
            case "register" -> {
                for (var r : Corgi.register(opts).registrations())
                    for (var item : r.items()) System.out.println(item.name() + " " + item.status());
            }
            case "status", "send" -> {
                try (var client = Corgi.connect(opts)) {
                    var agent = client.agent("invoice-reviewer");
                    try (var sub = agent.subscribe(e -> System.out.println(e.type()))) {
                        client.refresh();
                        boolean ok = agent.waitUntilAvailable(Duration.ofMinutes(1));
                        var s = agent.status();
                        System.out.printf("%s %s %s %s %s %s%n", s.enabled(), s.online(),
                                s.available(), s.ready(), s.bindingRevision(), s.reason());
                        if (!ok) throw new IllegalStateException();
                        if (next != null) {
                            client.reloadManifest(new ManifestInput.File(Path.of(next)), ReloadMode.WHEN_APPROVED);
                            var info = agent.info();
                            System.out.printf("%s %s %s%n", info.activeRevision(), info.desiredRevision(), info.pendingApproval());
                        }
                        if (mode.equals("send")) {
                            var task = agent.sendMessage(SendMessageRequest.ofData(Map.of("invoice", "範例發票"))).getTask();
                            System.out.println(task.getId() + " " + task.getState());
                        }
                    }
                }
            }
            default -> throw new IllegalArgumentException();
        }
    }
}
