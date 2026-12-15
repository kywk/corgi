import com.whippet.corgi.sdk.*;
import java.io.*;
import java.time.Duration;
import java.util.*;

public class Probe {
    public static void main(String[] args) throws Exception {
        var in = new BufferedReader(new InputStreamReader(System.in));
        var options = new Corgi.Options(args[0], in.readLine(), List.of(args[1], args[2]))
                .allowInsecureHttp(true).interval(Duration.ofMillis(200));
        try (var client = Corgi.connect(options)) {
            for (String line; (line = in.readLine()) != null;) {
                String[] f = line.split(" ");
                var p = client.project(f[1]);
                var a = p.agent(f[2]);
                if (f[0].equals("status")) {
                    var s = a.status();
                    System.out.println(!p.isAvailable() ? p.status().state().name()
                            : s.available() ? "ready" : s.reason() + " " + s.enabled());
                    continue;
                }
                var req = SendMessageRequest.ofData(Map.of("note_id", "welcome"));
                req.getMessage().setMessageId(f[3]);
                req.setConfiguration(SendMessageConfiguration.builder().returnImmediately(true).build());
                try {
                    System.out.println("task " + a.sendMessage(req).getTask().getId());
                } catch (AgentUnavailableException e) {
                    System.out.println("agent");
                } catch (ProjectUnavailableException e) {
                    System.out.println("project");
                } catch (CorgiApiException e) {
                    System.out.println(e.getStatusCode() + " " + e.getCode());
                }
            }
        }
    }
}
