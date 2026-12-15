package com.whippet.corgi.sdk;

import java.util.List;
import com.whippet.corgi.sdk.PlanResult.Problem;

public record RegistrationResult(PlanResult plan, List<Registration> registrations) {
    public RegistrationResult { registrations = List.copyOf(registrations); }

    public record Registration(String registrationId, List<Item> items, List<Problem> errors) {
        public Registration {
            items = List.copyOf(items);
            errors = errors == null ? List.of() : List.copyOf(errors);
        }
    }

    public record Item(String itemId, String kind, String name, long revision, String status,
                       String actionRequired, List<String> dependencies, String suggestion,
                       Problem error, String bindingId, Long bindingRevision) {
        public Item { dependencies = dependencies == null ? List.of() : List.copyOf(dependencies); }
    }
}
