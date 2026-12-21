import com.whippet.corgi.sdk.Client;
import java.util.List;
import java.util.Map;
import java.util.UUID;

public class Main {
    static String required(String key) {
        String value = System.getenv(key);
        if (value == null || value.isBlank()) throw new IllegalArgumentException(key);
        return value;
    }

    public static void main(String[] args) throws Exception {
        var client = new Client(required("CORGI_URL"), required("CORGI_TOKEN"));
        var agent = client.getAgent(required("CORGI_PROJECT"), required("CORGI_ALIAS"));
        String key = System.getenv("CORGI_RECOVER_MESSAGE_ID");
        if (key != null) {
            System.out.println(client.getTaskByMessageId(agent, key));
            return;
        }
        var message = Map.of("messageId", UUID.randomUUID().toString(), "role", "ROLE_USER",
                             "parts", List.of(Map.of("data", Map.of("text", "整理筆記"))));
        System.out.println(client.sendMessage(agent, Map.of("message", message)));
    }
}
