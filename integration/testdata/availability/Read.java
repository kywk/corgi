import com.fasterxml.jackson.databind.DeserializationFeature;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.HashSet;
import java.util.List;

public class Read {
    private static void check(boolean valid, String field) {
        if (!valid) throw new IllegalArgumentException(field);
    }

    public static void main(String[] args) throws Exception {
        var mapper = new ObjectMapper().enable(DeserializationFeature.FAIL_ON_TRAILING_TOKENS);
        var root = mapper.readTree(Files.readString(Path.of(args[0])));
        var steps = root.path("steps");
        check(steps.isArray() && !steps.isEmpty(), "steps");
        var ids = new HashSet<String>();
        for (JsonNode step : steps) {
            for (String field : List.of("id", "op", "project")) {
                var value = step.path(field);
                check(value.isTextual() && !value.textValue().isBlank(), field);
            }
            String id = step.get("id").textValue();
            check(ids.add(id), "duplicate id " + id);
            var expect = step.path("expect");
            var status = expect.path("status");
            check(status.isTextual() && !status.textValue().isBlank(), id + ".status");
            var visible = expect.path("visible");
            check(visible.isArray(), id + ".visible");
            for (JsonNode item : visible) check(item.isTextual(), id + ".visible");
            var error = expect.path("error");
            check(error.isNull() || error.isTextual(), id + ".error");
            for (String key : List.of("handshake", "status", "business", "execution", "admin")) {
                var count = expect.path("counts").path(key);
                check(count.isIntegralNumber() && count.bigIntegerValue().signum() >= 0, id + ".counts." + key);
            }
        }
        mapper.writeValue(System.out, root);
    }
}
