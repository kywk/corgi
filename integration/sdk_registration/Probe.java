import com.whippet.corgi.sdk.Corgi;
import com.whippet.corgi.sdk.ManifestInput;
import java.nio.file.Path;
import java.util.Set;

class Probe {
    public static void main(String[] args) {
        for (var path : args) {
            var manifest = Corgi.validate(new ManifestInput.File(Path.of(path)));
            System.out.println("[" + manifest.handshakeProject("manifest") + ","
                    + manifest.registration(Set.copyOf(manifest.resources())) + "]");
        }
    }
}
