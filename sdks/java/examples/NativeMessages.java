import com.whippet.corgi.sdk.*;
import java.time.Duration;
import java.util.List;
import java.util.Map;

public final class NativeMessages {
    public static void main(String[] args) throws Exception {
        if (args.length != 4 || !List.of("send", "stream", "get", "cancel").contains(args[0]))
            throw new IllegalArgumentException("send|stream PROJECT NAME TEXT or get|cancel PROJECT NAME TASK_ID");

        var options = new Corgi.Options(System.getenv("CORGI_ENDPOINT"),
                System.getenv("CORGI_API_KEY"), List.of(args[1]));
        try (var client = Corgi.connect(options)) {
            var agent = client.agent(args[2]);
            if (args[0].equals("get") || args[0].equals("cancel")) {
                show(args[0].equals("get") ? agent.getTask(args[3]) : agent.cancelTask(args[3]));
                return;
            }
            if (!agent.waitUntilAvailable(Duration.ofSeconds(15))) {
                System.err.println(agent.status().reason());
                return;
            }
            if (args[0].equals("stream")) {
                try (var events = agent.streamMessage(SendMessageRequest.ofText(args[3]))) {
                    for (var event : events) show(event.getTask());
                }
            } else {
                Task task = agent.send(args[3]).getTask();
                show(task);
                // Only resume when the application's task contract requests additional input.
                String answer = System.getenv("CORGI_EXAMPLE_ANSWER");
                if ("input_required".equals(task.getState()) && answer != null) {
                    var next = agent.resumeInput(task.getId(), task.getContextId(), Map.of("answer", answer));
                    show(next.getTask());
                }
            }
        }
    }

    private static void show(Task task) {
        System.out.println(task.getId() + " " + task.getState());
    }
}
