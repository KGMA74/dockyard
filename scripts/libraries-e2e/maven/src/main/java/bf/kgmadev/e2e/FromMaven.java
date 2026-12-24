package bf.kgmadev.e2e;

/** Uses the library the Gradle project published: Maven reads it back. */
public class FromMaven {
    public static String hello() {
        return "from maven, " + FromGradle.hello();
    }
}
