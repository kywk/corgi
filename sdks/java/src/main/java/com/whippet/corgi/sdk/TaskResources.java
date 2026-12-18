package com.whippet.corgi.sdk;

import java.util.List;

/** Skill packages loaded for this task, without file contents. */
public record TaskResources(List<Skill> skills) {
    public TaskResources { skills = List.copyOf(skills); }

    public record Skill(String name, String version, String manifestSha256, List<File> files, boolean loaded) {
        public Skill {
            if (name.isBlank() || version.isBlank() || !manifestSha256.matches("[0-9a-f]{64}") || !loaded)
                throw new IllegalArgumentException("Invalid skill evidence");
            files = List.copyOf(files);
        }
    }

    public record File(String path, String sha256) {
        public File {
            if (path.isBlank() || !sha256.matches("[0-9a-f]{64}"))
                throw new IllegalArgumentException("Invalid file evidence");
        }
    }
}
