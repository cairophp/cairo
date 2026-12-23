<?php

// Writes composer-semver.txt: what Composer's own code answers for the
// versions and constraints of its own tests, which version_test.go compares
// phpext's answers with.
//
//   php composer-semver.php SEMVER > composer-semver.txt
//
// SEMVER is a checkout of composer/semver with `composer install` run in
// it (its tests/ and vendor/autoload.php are read; the file here was
// written from its release 3.6.2). Nothing of it is copied but the strings
// its tests name: see third_party/NOTICES.

declare(strict_types=1);

namespace PHPUnit\Framework {
    class TestCase
    {
    }
}

namespace {
    use Composer\Semver\Comparator;
    use Composer\Semver\Semver;
    use Composer\Semver\VersionParser;

    $semver = $argv[1] ?? exit("usage: php composer-semver.php SEMVER\n");
    require $semver . '/vendor/autoload.php';
    require $semver . '/tests/SemverTest.php';
    require $semver . '/tests/VersionParserTest.php';

    $tests = 'Composer\Semver\VersionParserTest';
    $parser = new VersionParser();
    $line = static fn (string ...$fields): string => implode("\t", $fields) . "\n";
    $plain = static fn (string $s): bool => preg_match('/^[\x21-\x7e]+( [\x21-\x7e]+)*$/', $s) === 1;

    // The versions Composer's tests normalize, and those its constraints are
    // asked about: each is put to every constraint below.
    $versions = [];
    foreach ($tests::successfulNormalizedVersions() as [$version]) {
        $versions[$version] = true;
    }
    $asked = array_merge(Composer\Semver\SemverTest::satisfiesProviderPositive(), Composer\Semver\SemverTest::satisfiesProviderNegative());
    $constraints = [];
    foreach ($asked as [$version, $constraint]) {
        $versions[$version] = true;
        $constraints[$constraint] = true;
    }
    foreach (['simpleConstraints', 'wildcardConstraints', 'tildeConstraints', 'caretConstraints', 'hyphenConstraints', 'constraintProvider', 'multiConstraintProvider', 'multiConstraintProvider2'] as $provider) {
        foreach ($tests::$provider() as [$constraint]) {
            $constraints[$constraint] = true;
        }
    }
    // What security advisories write: ranges with a comma and alternatives.
    foreach (['>=1.0.0,<1.21.16|>=2.0.0,<2.1.16|>=2.2.0,<2.5.10', '<1.21.2', '>=5.0,<5.3.14|>=6.0,<6.0.2', '<=6.2.0', '>=2.0.0-beta1,<2.0.3', '*'] as $constraint) {
        $constraints[$constraint] = true;
    }
    // Versions around the bounds of those constraints.
    foreach (['0.5.4-alpha', '0.5.4-beta1', '1.2.0-alpha1', '1.2.0-beta1', '1.2.0-RC1', '1.2.3-beta1', '1.2.3-beta3', '2.0.0-dev', '2.0.0-RC1', '2.0.3', '2.1.15', '2.1.16', '2.5.9', '2.5.10', '6.0.1', '6.0.2', '6.2.0', '6.2.1', '2.3.0-dev', '2.3.1', '3.0.0', '3.0.1'] as $version) {
        $versions[$version] = true;
    }
    $versions = array_values(array_filter(array_map('strval', array_keys($versions)), $plain));
    $constraints = array_values(array_filter(array_map('strval', array_keys($constraints)), $plain));
    sort($versions, SORT_STRING);
    sort($constraints, SORT_STRING);

    echo "# What composer/semver answers for the versions and constraints of its own\n";
    echo "# tests: written by composer-semver.php, not by hand. Fields are separated\n";
    echo "# by a tab.\n";
    echo "#   V  version           a version that Composer reads, in the order of the marks below\n";
    echo "#   <|=|>  a  b          a is before, the same as or after b\n";
    echo "#   C  constraint  marks one mark for each V: + the constraint takes it, - it does not\n";
    echo "# A version or a constraint that Composer itself refuses has no line.\n";

    $normal = [];
    foreach ($versions as $version) {
        try {
            $normal[$version] = $parser->normalize($version);
            echo $line('V', $version);
        } catch (\UnexpectedValueException) {
        }
    }
    $names = array_keys($normal);
    foreach ($names as $i => $a) {
        foreach ([1, 7, 23] as $step) {
            $b = $names[($i + $step) % count($names)];
            $order = Comparator::lessThan($normal[$a], $normal[$b]) ? '<' : (Comparator::greaterThan($normal[$a], $normal[$b]) ? '>' : '=');
            echo $line($order, (string) $a, (string) $b);
        }
    }
    foreach ($constraints as $constraint) {
        try {
            $marks = '';
            foreach ($names as $version) {
                $marks .= Semver::satisfies((string) $version, $constraint) ? '+' : '-';
            }
            echo $line('C', $constraint, $marks);
        } catch (\UnexpectedValueException) {
        }
    }
}
