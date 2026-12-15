import com.whippet.corgi.sdk.*;
import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.time.Duration;
import java.util.List;

public class Probe {
    private static void check(boolean ok, String stage) {
        if (!ok) throw new AssertionError(stage);
    }

    private static String send(AgentClient agent, String label) throws InterruptedException {
        check(agent.waitUntilReady(Duration.ofSeconds(15)), label + " readiness");
        Task task = agent.sendAndWait(SendMessageRequest.ofText("pa41-" + label));
        check(task != null && task.getId() != null && !task.getId().isBlank()
                && "TASK_STATE_COMPLETED".equals(task.getStatus().getState()), label);
        return task.getId();
    }

    public static void main(String[] args) throws Exception {
        var input = new BufferedReader(new InputStreamReader(System.in));
        String endpoint = System.getenv("CORGI_ENDPOINT");
        String a = System.getenv("PA41_A"), b = System.getenv("PA41_B"), x = System.getenv("PA41_X");
        var options = new Corgi.Options(endpoint, System.getenv("CORGI_API_KEY"), List.of(a, b))
                .allowInsecureHttp(endpoint.startsWith("http://")).interval(Duration.ofMillis(250));
        try (var client = Corgi.connect(options)) {
            var ax = client.project(a).agent(x);
            var ay = client.project(a).agent(System.getenv("PA41_Y"));
            var bx = client.project(b).agent(x);
            String first = send(ax, "fast");
            send(ay, "sibling");
            send(bx, "slow");
            long revision = ax.status().revision();
            System.out.println("READY");
            String signal = input.readLine();
            if ("STALE".equals(signal)) {
                try {
                    ax.send("pa41-stale");
                    throw new AssertionError("stale accepted");
                } catch (CorgiApiException e) {
                    check(e.getStatusCode() == 403 && "target_disabled".equals(e.getCode()), "stale");
                }
            } else check("DISABLED".equals(signal), "expected DISABLED");

            long start = System.nanoTime();
            while (true) {
                var status = ax.status();
                if (status.revision() > revision && !status.enabled() && !status.available()
                        && "target_disabled".equals(status.reason())) break;
                check(System.nanoTime() - start < Duration.ofSeconds(15).toNanos(), "disabled snapshot");
                Thread.sleep(20);
            }
            try {
                ax.send("pa41-blocked");
                throw new AssertionError("local denial missing");
            } catch (AgentUnavailableException e) {
                check("target_disabled".equals(e.status().reason()), "local denial");
            }
            send(ay, "sibling");
            send(bx, "peer");
            System.out.println("BLOCKED");
            check("ENABLED".equals(input.readLine()), "expected ENABLED");
            check(!first.equals(send(ax, "restored")), "new task");
            System.out.println("RESTORED");
        } catch (CorgiApiException e) {
            throw new AssertionError("SDK error HTTP " + e.getStatusCode());
        }
    }
}
