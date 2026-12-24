plugins {
    `java-library`
    `maven-publish`
}

group = "bf.kgmadev"
version = "1.0.0"

// Same sources, same bytes: publishing twice must pass.
tasks.withType<AbstractArchiveTask>().configureEach {
    isPreserveFileTimestamps = false
    isReproducibleFileOrder = true
}

publishing {
    publications { create<MavenPublication>("lib") { from(components["java"]) } }
    repositories {
        maven {
            name = "dockyard"
            url = uri(System.getenv("DOCKYARD_URL") + "/maven")
            isAllowInsecureProtocol = true // the test server is plain HTTP
            credentials {
                username = System.getenv("DOCKYARD_USER")
                password = System.getenv("DOCKYARD_TOKEN")
            }
        }
    }
}
