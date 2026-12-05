---
author: keenan
created: 2026-12-05T01:22:12Z
reply_to: ""
---
CR #17 takes the first two items.

- **prepare --force over the agent**: clone → upload binary via control-socket stdin → atomic replace → launchd kickstart → root self-test → clean shutdown → promote. Falls back to SSH if anything fails; first-time prep still uses SSH because there is no agent yet.
- **Docker credential helpers**: credHelpers/credsStore via docker-credential-<helper> get, with fallback to static auths; flags/env still win.

Verified:  in 28 s with no SSH/DHCP, image boots, guest agent md5 matches the host build, no run left. Tests cover the helper paths. Test Suite 'All tests' started at 2026-12-04 17:22:04.873.
Test Suite 'PacaRuntimeTests.xctest' started at 2026-12-04 17:22:04.874.
Test Suite 'FileLockTests' started at 2026-12-04 17:22:04.874.
Test Case '-[PacaRuntimeTests.FileLockTests testSecondHolderIsRejectedUntilReleased]' started.
Test Case '-[PacaRuntimeTests.FileLockTests testSecondHolderIsRejectedUntilReleased]' passed (0.002 seconds).
Test Suite 'FileLockTests' passed at 2026-12-04 17:22:04.875.
	 Executed 1 test, with 0 failures (0 unexpected) in 0.002 (0.002) seconds
Test Suite 'GuestConfigTests' started at 2026-12-04 17:22:04.875.
Test Case '-[PacaRuntimeTests.GuestConfigTests testDecodesDarwinConfig]' started.
Test Case '-[PacaRuntimeTests.GuestConfigTests testDecodesDarwinConfig]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.GuestConfigTests testDecodesLinuxConfig]' started.
Test Case '-[PacaRuntimeTests.GuestConfigTests testDecodesLinuxConfig]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.GuestConfigTests testLoadAndSaveRoundTrip]' started.
Test Case '-[PacaRuntimeTests.GuestConfigTests testLoadAndSaveRoundTrip]' passed (0.001 seconds).
Test Case '-[PacaRuntimeTests.GuestConfigTests testMissingConfigFileThrows]' started.
Test Case '-[PacaRuntimeTests.GuestConfigTests testMissingConfigFileThrows]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.GuestConfigTests testUnknownKeysAreIgnored]' started.
Test Case '-[PacaRuntimeTests.GuestConfigTests testUnknownKeysAreIgnored]' passed (0.000 seconds).
Test Suite 'GuestConfigTests' passed at 2026-12-04 17:22:04.878.
	 Executed 5 tests, with 0 failures (0 unexpected) in 0.002 (0.002) seconds
Test Suite 'GuestNetworkAddressTests' started at 2026-12-04 17:22:04.878.
Test Case '-[PacaRuntimeTests.GuestNetworkAddressTests testStaticAddressDiffersBySeed]' started.
Test Case '-[PacaRuntimeTests.GuestNetworkAddressTests testStaticAddressDiffersBySeed]' passed (2.196 seconds).
Test Case '-[PacaRuntimeTests.GuestNetworkAddressTests testStaticAddressIsDeterministicAndInReservedRange]' started.
Test Case '-[PacaRuntimeTests.GuestNetworkAddressTests testStaticAddressIsDeterministicAndInReservedRange]' passed (2.196 seconds).
Test Suite 'GuestNetworkAddressTests' passed at 2026-12-04 17:22:09.271.
	 Executed 2 tests, with 0 failures (0 unexpected) in 4.392 (4.393) seconds
Test Suite 'GuestNetworkTests' started at 2026-12-04 17:22:09.271.
Test Case '-[PacaRuntimeTests.GuestNetworkTests testFindsNewestLeaseForMAC]' started.
Test Case '-[PacaRuntimeTests.GuestNetworkTests testFindsNewestLeaseForMAC]' passed (0.001 seconds).
Test Case '-[PacaRuntimeTests.GuestNetworkTests testNormalizesMACBeforeMatching]' started.
Test Case '-[PacaRuntimeTests.GuestNetworkTests testNormalizesMACBeforeMatching]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.GuestNetworkTests testReturnsNilForUnknownMAC]' started.
Test Case '-[PacaRuntimeTests.GuestNetworkTests testReturnsNilForUnknownMAC]' passed (0.000 seconds).
Test Suite 'GuestNetworkTests' passed at 2026-12-04 17:22:09.273.
	 Executed 3 tests, with 0 failures (0 unexpected) in 0.002 (0.003) seconds
Test Suite 'ImagePreparationTests' started at 2026-12-04 17:22:09.274.
Test Case '-[PacaRuntimeTests.ImagePreparationTests testLaunchdPlistCarriesLabelAndPort]' started.
Test Case '-[PacaRuntimeTests.ImagePreparationTests testLaunchdPlistCarriesLabelAndPort]' passed (0.001 seconds).
Test Case '-[PacaRuntimeTests.ImagePreparationTests testMarkerRoundTrip]' started.
Test Case '-[PacaRuntimeTests.ImagePreparationTests testMarkerRoundTrip]' passed (0.003 seconds).
Test Suite 'ImagePreparationTests' passed at 2026-12-04 17:22:09.278.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.004 (0.004) seconds
Test Suite 'MACAddressTests' started at 2026-12-04 17:22:09.278.
Test Case '-[PacaRuntimeTests.MACAddressTests testGeneratedAddressIsUnicastAndLocal]' started.
Test Case '-[PacaRuntimeTests.MACAddressTests testGeneratedAddressIsUnicastAndLocal]' passed (0.004 seconds).
Test Case '-[PacaRuntimeTests.MACAddressTests testRejectsUnicastUniversalAndGarbage]' started.
Test Case '-[PacaRuntimeTests.MACAddressTests testRejectsUnicastUniversalAndGarbage]' passed (0.000 seconds).
Test Suite 'MACAddressTests' passed at 2026-12-04 17:22:09.282.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.004 (0.004) seconds
Test Suite 'OCIContractTests' started at 2026-12-04 17:22:09.282.
Test Case '-[PacaRuntimeTests.OCIContractTests testLoadBundleResolvesRootfsAndAnnotations]' started.
Test Case '-[PacaRuntimeTests.OCIContractTests testLoadBundleResolvesRootfsAndAnnotations]' passed (0.003 seconds).
Test Case '-[PacaRuntimeTests.OCIContractTests testPathMapping]' started.
Test Case '-[PacaRuntimeTests.OCIContractTests testPathMapping]' passed (0.002 seconds).
Test Case '-[PacaRuntimeTests.OCIContractTests testSignals]' started.
Test Case '-[PacaRuntimeTests.OCIContractTests testSignals]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.OCIContractTests testStateJSON]' started.
Test Case '-[PacaRuntimeTests.OCIContractTests testStateJSON]' passed (0.001 seconds).
Test Suite 'OCIContractTests' passed at 2026-12-04 17:22:09.289.
	 Executed 4 tests, with 0 failures (0 unexpected) in 0.006 (0.006) seconds
Test Suite 'RunIDTests' started at 2026-12-04 17:22:09.289.
Test Case '-[PacaRuntimeTests.RunIDTests testRunIDIsFilesystemSafe]' started.
Test Case '-[PacaRuntimeTests.RunIDTests testRunIDIsFilesystemSafe]' passed (0.001 seconds).
Test Suite 'RunIDTests' passed at 2026-12-04 17:22:09.289.
	 Executed 1 test, with 0 failures (0 unexpected) in 0.001 (0.001) seconds
Test Suite 'RunStateTests' started at 2026-12-04 17:22:09.289.
Test Case '-[PacaRuntimeTests.RunStateTests testAliveCheck]' started.
Test Case '-[PacaRuntimeTests.RunStateTests testAliveCheck]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.RunStateTests testListSkipsDirectoriesWithoutState]' started.
Test Case '-[PacaRuntimeTests.RunStateTests testListSkipsDirectoriesWithoutState]' passed (0.002 seconds).
Test Case '-[PacaRuntimeTests.RunStateTests testRoundTripAndNameValidation]' started.
Test Case '-[PacaRuntimeTests.RunStateTests testRoundTripAndNameValidation]' passed (0.001 seconds).
Test Suite 'RunStateTests' passed at 2026-12-04 17:22:09.293.
	 Executed 3 tests, with 0 failures (0 unexpected) in 0.004 (0.004) seconds
Test Suite 'SSHQuoteTests' started at 2026-12-04 17:22:09.293.
Test Case '-[PacaRuntimeTests.SSHQuoteTests testEscapesSingleQuotes]' started.
Test Case '-[PacaRuntimeTests.SSHQuoteTests testEscapesSingleQuotes]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.SSHQuoteTests testQuotesShellMetacharacters]' started.
Test Case '-[PacaRuntimeTests.SSHQuoteTests testQuotesShellMetacharacters]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.SSHQuoteTests testQuotesSimpleArgument]' started.
Test Case '-[PacaRuntimeTests.SSHQuoteTests testQuotesSimpleArgument]' passed (0.000 seconds).
Test Suite 'SSHQuoteTests' passed at 2026-12-04 17:22:09.294.
	 Executed 3 tests, with 0 failures (0 unexpected) in 0.001 (0.001) seconds
Test Suite 'ShareSpecTests' started at 2026-12-04 17:22:09.294.
Test Case '-[PacaRuntimeTests.ShareSpecTests testDefaultTagAndMountPoint]' started.
Test Case '-[PacaRuntimeTests.ShareSpecTests testDefaultTagAndMountPoint]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.ShareSpecTests testEmptyTagFallsBackToDirectoryName]' started.
Test Case '-[PacaRuntimeTests.ShareSpecTests testEmptyTagFallsBackToDirectoryName]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.ShareSpecTests testExplicitTagAndReadOnly]' started.
Test Case '-[PacaRuntimeTests.ShareSpecTests testExplicitTagAndReadOnly]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.ShareSpecTests testRejectsInvalidTag]' started.
Test Case '-[PacaRuntimeTests.ShareSpecTests testRejectsInvalidTag]' passed (0.000 seconds).
Test Case '-[PacaRuntimeTests.ShareSpecTests testRejectsRelativePath]' started.
Test Case '-[PacaRuntimeTests.ShareSpecTests testRejectsRelativePath]' passed (0.000 seconds).
Test Suite 'ShareSpecTests' passed at 2026-12-04 17:22:09.296.
	 Executed 5 tests, with 0 failures (0 unexpected) in 0.001 (0.002) seconds
Test Suite 'UnixSocketTests' started at 2026-12-04 17:22:09.296.
Test Case '-[PacaRuntimeTests.UnixSocketTests testFrameExchangeOverUnixSocket]' started.
Test Case '-[PacaRuntimeTests.UnixSocketTests testFrameExchangeOverUnixSocket]' passed (0.001 seconds).
Test Suite 'UnixSocketTests' passed at 2026-12-04 17:22:09.297.
	 Executed 1 test, with 0 failures (0 unexpected) in 0.001 (0.001) seconds
Test Suite 'PacaRuntimeTests.xctest' passed at 2026-12-04 17:22:09.297.
	 Executed 32 tests, with 0 failures (0 unexpected) in 4.419 (4.424) seconds
Test Suite 'All tests' passed at 2026-12-04 17:22:09.297.
	 Executed 32 tests, with 0 failures (0 unexpected) in 4.419 (4.425) seconds
Test Suite 'All tests' started at 2026-12-04 17:22:09.380.
Test Suite 'PacaProtocolTests.xctest' started at 2026-12-04 17:22:09.380.
Test Suite 'ControlMessageTests' started at 2026-12-04 17:22:09.380.
Test Case '-[PacaProtocolTests.ControlMessageTests testControlFrameTypesAreStable]' started.
Test Case '-[PacaProtocolTests.ControlMessageTests testControlFrameTypesAreStable]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.ControlMessageTests testSignalMessageRoundTrip]' started.
Test Case '-[PacaProtocolTests.ControlMessageTests testSignalMessageRoundTrip]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.ControlMessageTests testStatusMessageRoundTrip]' started.
Test Case '-[PacaProtocolTests.ControlMessageTests testStatusMessageRoundTrip]' passed (0.000 seconds).
Test Suite 'ControlMessageTests' passed at 2026-12-04 17:22:09.382.
	 Executed 3 tests, with 0 failures (0 unexpected) in 0.001 (0.001) seconds
Test Suite 'FrameSocketTests' started at 2026-12-04 17:22:09.382.
Test Case '-[PacaProtocolTests.FrameSocketTests testExecRequestRoundTrip]' started.
Test Case '-[PacaProtocolTests.FrameSocketTests testExecRequestRoundTrip]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.FrameSocketTests testJSONRoundTrip]' started.
Test Case '-[PacaProtocolTests.FrameSocketTests testJSONRoundTrip]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.FrameSocketTests testLargeFrame]' started.
Test Case '-[PacaProtocolTests.FrameSocketTests testLargeFrame]' passed (0.113 seconds).
Test Case '-[PacaProtocolTests.FrameSocketTests testOversizedFrameIsRejected]' started.
Test Case '-[PacaProtocolTests.FrameSocketTests testOversizedFrameIsRejected]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.FrameSocketTests testPeerCloseThrowsClosed]' started.
Test Case '-[PacaProtocolTests.FrameSocketTests testPeerCloseThrowsClosed]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.FrameSocketTests testStreamsPreserveOrderAndBytes]' started.
Test Case '-[PacaProtocolTests.FrameSocketTests testStreamsPreserveOrderAndBytes]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.FrameSocketTests testUnknownFrameTypeIsRejected]' started.
Test Case '-[PacaProtocolTests.FrameSocketTests testUnknownFrameTypeIsRejected]' passed (0.000 seconds).
Test Suite 'FrameSocketTests' passed at 2026-12-04 17:22:09.496.
	 Executed 7 tests, with 0 failures (0 unexpected) in 0.114 (0.114) seconds
Test Suite 'NetworkMessageTests' started at 2026-12-04 17:22:09.496.
Test Case '-[PacaProtocolTests.NetworkMessageTests testNetworkFrameTypeIsStable]' started.
Test Case '-[PacaProtocolTests.NetworkMessageTests testNetworkFrameTypeIsStable]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.NetworkMessageTests testNetworkMessageRoundTrips]' started.
Test Case '-[PacaProtocolTests.NetworkMessageTests testNetworkMessageRoundTrips]' passed (0.000 seconds).
Test Suite 'NetworkMessageTests' passed at 2026-12-04 17:22:09.497.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.000 (0.000) seconds
Test Suite 'ProtocolMessageTests' started at 2026-12-04 17:22:09.497.
Test Case '-[PacaProtocolTests.ProtocolMessageTests testDefaultPort]' started.
Test Case '-[PacaProtocolTests.ProtocolMessageTests testDefaultPort]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.ProtocolMessageTests testErrorMessageRoundTrip]' started.
Test Case '-[PacaProtocolTests.ProtocolMessageTests testErrorMessageRoundTrip]' passed (0.000 seconds).
Test Suite 'ProtocolMessageTests' passed at 2026-12-04 17:22:09.497.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.000 (0.000) seconds
Test Suite 'StartFrameTests' started at 2026-12-04 17:22:09.497.
Test Case '-[PacaProtocolTests.StartFrameTests testLifecycleFrameTypesAreStable]' started.
Test Case '-[PacaProtocolTests.StartFrameTests testLifecycleFrameTypesAreStable]' passed (0.000 seconds).
Test Suite 'StartFrameTests' passed at 2026-12-04 17:22:09.497.
	 Executed 1 test, with 0 failures (0 unexpected) in 0.000 (0.000) seconds
Test Suite 'StdinMessageTests' started at 2026-12-04 17:22:09.497.
Test Case '-[PacaProtocolTests.StdinMessageTests testExecRequestCarriesStdinFlag]' started.
Test Case '-[PacaProtocolTests.StdinMessageTests testExecRequestCarriesStdinFlag]' passed (0.000 seconds).
Test Case '-[PacaProtocolTests.StdinMessageTests testStdinFrameTypesAreStable]' started.
Test Case '-[PacaProtocolTests.StdinMessageTests testStdinFrameTypesAreStable]' passed (0.000 seconds).
Test Suite 'StdinMessageTests' passed at 2026-12-04 17:22:09.497.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.000 (0.000) seconds
Test Suite 'PacaProtocolTests.xctest' passed at 2026-12-04 17:22:09.497.
	 Executed 17 tests, with 0 failures (0 unexpected) in 0.116 (0.117) seconds
Test Suite 'All tests' passed at 2026-12-04 17:22:09.498.
	 Executed 17 tests, with 0 failures (0 unexpected) in 0.116 (0.118) seconds
Test Suite 'All tests' started at 2026-12-04 17:22:09.565.
Test Suite 'PacaOCITests.xctest' started at 2026-12-04 17:22:09.565.
Test Suite 'AssemblyTests' started at 2026-12-04 17:22:09.565.
Test Case '-[PacaOCITests.AssemblyTests testAssemblesTartImage]' started.
Test Case '-[PacaOCITests.AssemblyTests testAssemblesTartImage]' passed (0.014 seconds).
Test Case '-[PacaOCITests.AssemblyTests testForceReplacesExistingDirectory]' started.
Test Case '-[PacaOCITests.AssemblyTests testForceReplacesExistingDirectory]' passed (0.010 seconds).
Test Case '-[PacaOCITests.AssemblyTests testRefusesExistingDirectoryWithoutForce]' started.
Test Case '-[PacaOCITests.AssemblyTests testRefusesExistingDirectoryWithoutForce]' passed (0.007 seconds).
Test Case '-[PacaOCITests.AssemblyTests testRejectsConfigWithoutRequiredKeys]' started.
Test Case '-[PacaOCITests.AssemblyTests testRejectsConfigWithoutRequiredKeys]' passed (0.006 seconds).
Test Case '-[PacaOCITests.AssemblyTests testRejectsUnsupportedOverlayMediaType]' started.
Test Case '-[PacaOCITests.AssemblyTests testRejectsUnsupportedOverlayMediaType]' passed (0.006 seconds).
Test Case '-[PacaOCITests.AssemblyTests testRejectsWrongUncompressedDigest]' started.
Test Case '-[PacaOCITests.AssemblyTests testRejectsWrongUncompressedDigest]' passed (0.007 seconds).
Test Suite 'AssemblyTests' passed at 2026-12-04 17:22:09.616.
	 Executed 6 tests, with 0 failures (0 unexpected) in 0.050 (0.051) seconds
Test Suite 'AuthChallengeTests' started at 2026-12-04 17:22:09.616.
Test Case '-[PacaOCITests.AuthChallengeTests testBearerChallenge]' started.
Test Case '-[PacaOCITests.AuthChallengeTests testBearerChallenge]' passed (0.000 seconds).
Test Case '-[PacaOCITests.AuthChallengeTests testSchemeOnly]' started.
Test Case '-[PacaOCITests.AuthChallengeTests testSchemeOnly]' passed (0.000 seconds).
Test Case '-[PacaOCITests.AuthChallengeTests testSpacingAndEmptyHeader]' started.
Test Case '-[PacaOCITests.AuthChallengeTests testSpacingAndEmptyHeader]' passed (0.000 seconds).
Test Suite 'AuthChallengeTests' passed at 2026-12-04 17:22:09.617.
	 Executed 3 tests, with 0 failures (0 unexpected) in 0.000 (0.001) seconds
Test Suite 'ContentStoreTests' started at 2026-12-04 17:22:09.617.
Test Case '-[PacaOCITests.ContentStoreTests testDeduplicates]' started.
Test Case '-[PacaOCITests.ContentStoreTests testDeduplicates]' passed (0.002 seconds).
Test Case '-[PacaOCITests.ContentStoreTests testExpectedDigestMismatchThrows]' started.
Test Case '-[PacaOCITests.ContentStoreTests testExpectedDigestMismatchThrows]' passed (0.001 seconds).
Test Case '-[PacaOCITests.ContentStoreTests testLayoutMarkerExists]' started.
Test Case '-[PacaOCITests.ContentStoreTests testLayoutMarkerExists]' passed (0.001 seconds).
Test Case '-[PacaOCITests.ContentStoreTests testPutGetRoundtrip]' started.
Test Case '-[PacaOCITests.ContentStoreTests testPutGetRoundtrip]' passed (0.002 seconds).
Test Suite 'ContentStoreTests' passed at 2026-12-04 17:22:09.622.
	 Executed 4 tests, with 0 failures (0 unexpected) in 0.005 (0.005) seconds
Test Suite 'CredentialHelperTests' started at 2026-12-04 17:22:09.622.
Test Case '-[PacaOCITests.CredentialHelperTests testCredHelpersAreExecuted]' started.
Test Case '-[PacaOCITests.CredentialHelperTests testCredHelpersAreExecuted]' passed (0.196 seconds).
Test Case '-[PacaOCITests.CredentialHelperTests testCredsStoreIsUsed]' started.
Test Case '-[PacaOCITests.CredentialHelperTests testCredsStoreIsUsed]' passed (0.137 seconds).
Test Case '-[PacaOCITests.CredentialHelperTests testMissingHelperFallsBackToAuths]' started.
Test Case '-[PacaOCITests.CredentialHelperTests testMissingHelperFallsBackToAuths]' passed (0.003 seconds).
Test Suite 'CredentialHelperTests' passed at 2026-12-04 17:22:09.959.
	 Executed 3 tests, with 0 failures (0 unexpected) in 0.337 (0.337) seconds
Test Suite 'DigestTests' started at 2026-12-04 17:22:09.959.
Test Case '-[PacaOCITests.DigestTests testKnownSha256]' started.
Test Case '-[PacaOCITests.DigestTests testKnownSha256]' passed (0.001 seconds).
Test Case '-[PacaOCITests.DigestTests testParse]' started.
Test Case '-[PacaOCITests.DigestTests testParse]' passed (0.000 seconds).
Test Suite 'DigestTests' passed at 2026-12-04 17:22:09.960.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.001 (0.001) seconds
Test Suite 'ImageNameTests' started at 2026-12-04 17:22:09.960.
Test Case '-[PacaOCITests.ImageNameTests testDefaultNameSanitizes]' started.
Test Case '-[PacaOCITests.ImageNameTests testDefaultNameSanitizes]' passed (0.000 seconds).
Test Suite 'ImageNameTests' passed at 2026-12-04 17:22:09.961.
	 Executed 1 test, with 0 failures (0 unexpected) in 0.000 (0.001) seconds
Test Suite 'ManifestSelectionTests' started at 2026-12-04 17:22:09.961.
Test Case '-[PacaOCITests.ManifestSelectionTests testRejectsLinuxOnlyIndex]' started.
Test Case '-[PacaOCITests.ManifestSelectionTests testRejectsLinuxOnlyIndex]' passed (0.001 seconds).
Test Case '-[PacaOCITests.ManifestSelectionTests testSelectsDarwinArm64]' started.
Test Case '-[PacaOCITests.ManifestSelectionTests testSelectsDarwinArm64]' passed (0.000 seconds).
Test Suite 'ManifestSelectionTests' passed at 2026-12-04 17:22:09.962.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.001 (0.001) seconds
Test Suite 'ReferenceTests' started at 2026-12-04 17:22:09.962.
Test Case '-[PacaOCITests.ReferenceTests testBareNameIsDockerHubLibrary]' started.
Test Case '-[PacaOCITests.ReferenceTests testBareNameIsDockerHubLibrary]' passed (0.000 seconds).
Test Case '-[PacaOCITests.ReferenceTests testDigestReference]' started.
Test Case '-[PacaOCITests.ReferenceTests testDigestReference]' passed (0.000 seconds).
Test Case '-[PacaOCITests.ReferenceTests testDockerHubNamespace]' started.
Test Case '-[PacaOCITests.ReferenceTests testDockerHubNamespace]' passed (0.000 seconds).
Test Case '-[PacaOCITests.ReferenceTests testFullReference]' started.
Test Case '-[PacaOCITests.ReferenceTests testFullReference]' passed (0.000 seconds).
Test Case '-[PacaOCITests.ReferenceTests testInvalidReferences]' started.
Test Case '-[PacaOCITests.ReferenceTests testInvalidReferences]' passed (0.000 seconds).
Test Case '-[PacaOCITests.ReferenceTests testRegistryWithPort]' started.
Test Case '-[PacaOCITests.ReferenceTests testRegistryWithPort]' passed (0.000 seconds).
Test Case '-[PacaOCITests.ReferenceTests testTagAndDigest]' started.
Test Case '-[PacaOCITests.ReferenceTests testTagAndDigest]' passed (0.000 seconds).
Test Case '-[PacaOCITests.ReferenceTests testTrailingSlashIsTrimmed]' started.
Test Case '-[PacaOCITests.ReferenceTests testTrailingSlashIsTrimmed]' passed (0.000 seconds).
Test Suite 'ReferenceTests' passed at 2026-12-04 17:22:09.965.
	 Executed 8 tests, with 0 failures (0 unexpected) in 0.002 (0.003) seconds
Test Suite 'RegistryAuthTests' started at 2026-12-04 17:22:09.965.
Test Case '-[PacaOCITests.RegistryAuthTests testBasicHeader]' started.
Test Case '-[PacaOCITests.RegistryAuthTests testBasicHeader]' passed (0.000 seconds).
Test Case '-[PacaOCITests.RegistryAuthTests testDockerConfigAuthsAndAliases]' started.
Test Case '-[PacaOCITests.RegistryAuthTests testDockerConfigAuthsAndAliases]' passed (0.000 seconds).
Test Case '-[PacaOCITests.RegistryAuthTests testExplicitCredentialsWin]' started.
Test Case '-[PacaOCITests.RegistryAuthTests testExplicitCredentialsWin]' passed (0.000 seconds).
Test Case '-[PacaOCITests.RegistryAuthTests testIncompleteFlagsAreRejected]' started.
Test Case '-[PacaOCITests.RegistryAuthTests testIncompleteFlagsAreRejected]' passed (0.000 seconds).
Test Case '-[PacaOCITests.RegistryAuthTests testSchemeForLoopbackAndHostedRegistries]' started.
Test Case '-[PacaOCITests.RegistryAuthTests testSchemeForLoopbackAndHostedRegistries]' passed (0.005 seconds).
Test Suite 'RegistryAuthTests' passed at 2026-12-04 17:22:09.972.
	 Executed 5 tests, with 0 failures (0 unexpected) in 0.006 (0.007) seconds
Test Suite 'PacaOCITests.xctest' passed at 2026-12-04 17:22:09.972.
	 Executed 34 tests, with 0 failures (0 unexpected) in 0.403 (0.407) seconds
Test Suite 'All tests' passed at 2026-12-04 17:22:09.972.
	 Executed 34 tests, with 0 failures (0 unexpected) in 0.403 (0.408) seconds
Test Suite 'All tests' started at 2026-12-04 17:22:10.050.
Test Suite 'PacaBenchTests.xctest' started at 2026-12-04 17:22:10.051.
Test Suite 'CSVTests' started at 2026-12-04 17:22:10.051.
Test Case '-[PacaBenchTests.CSVTests testEscaping]' started.
Test Case '-[PacaBenchTests.CSVTests testEscaping]' passed (0.000 seconds).
Test Case '-[PacaBenchTests.CSVTests testRowsCarryMachinePin]' started.
Test Case '-[PacaBenchTests.CSVTests testRowsCarryMachinePin]' passed (0.000 seconds).
Test Suite 'CSVTests' passed at 2026-12-04 17:22:10.052.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.001 (0.001) seconds
Test Suite 'FormatTests' started at 2026-12-04 17:22:10.052.
Test Case '-[PacaBenchTests.FormatTests testBytes]' started.
Test Case '-[PacaBenchTests.FormatTests testBytes]' passed (0.000 seconds).
Test Case '-[PacaBenchTests.FormatTests testNumbers]' started.
Test Case '-[PacaBenchTests.FormatTests testNumbers]' passed (0.000 seconds).
Test Suite 'FormatTests' passed at 2026-12-04 17:22:10.053.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.000 (0.000) seconds
Test Suite 'ParsingTests' started at 2026-12-04 17:22:10.053.
Test Case '-[PacaBenchTests.ParsingTests testGuestResidentPages]' started.
Test Case '-[PacaBenchTests.ParsingTests testGuestResidentPages]' passed (0.000 seconds).
Test Case '-[PacaBenchTests.ParsingTests testGuestResidentRejectsGarbage]' started.
Test Case '-[PacaBenchTests.ParsingTests testGuestResidentRejectsGarbage]' passed (0.000 seconds).
Test Suite 'ParsingTests' passed at 2026-12-04 17:22:10.053.
	 Executed 2 tests, with 0 failures (0 unexpected) in 0.000 (0.000) seconds
Test Suite 'StatsTests' started at 2026-12-04 17:22:10.053.
Test Case '-[PacaBenchTests.StatsTests testQuantilesInterpolate]' started.
Test Case '-[PacaBenchTests.StatsTests testQuantilesInterpolate]' passed (0.000 seconds).
Test Case '-[PacaBenchTests.StatsTests testSingleSample]' started.
Test Case '-[PacaBenchTests.StatsTests testSingleSample]' passed (0.000 seconds).
Test Case '-[PacaBenchTests.StatsTests testUnsortedInput]' started.
Test Case '-[PacaBenchTests.StatsTests testUnsortedInput]' passed (0.000 seconds).
Test Suite 'StatsTests' passed at 2026-12-04 17:22:10.054.
	 Executed 3 tests, with 0 failures (0 unexpected) in 0.000 (0.001) seconds
Test Suite 'PacaBenchTests.xctest' passed at 2026-12-04 17:22:10.054.
	 Executed 9 tests, with 0 failures (0 unexpected) in 0.002 (0.002) seconds
Test Suite 'All tests' passed at 2026-12-04 17:22:10.054.
	 Executed 9 tests, with 0 failures (0 unexpected) in 0.002 (0.003) seconds
◇ Test run started.
↳ Testing Library Version: 2403
↳ Target Platform: arm64e-apple-macos14.0
✔ Test run with 0 tests in 0 suites passed after 0.001 seconds.
◇ Test run started.
↳ Testing Library Version: 2403
↳ Target Platform: arm64e-apple-macos14.0
✔ Test run with 0 tests in 0 suites passed after 0.001 seconds.
◇ Test run started.
↳ Testing Library Version: 2403
↳ Target Platform: arm64e-apple-macos14.0
✔ Test run with 0 tests in 0 suites passed after 0.001 seconds.
◇ Test run started.
↳ Testing Library Version: 2403
↳ Target Platform: arm64e-apple-macos14.0
✔ Test run with 0 tests in 0 suites passed after 0.001 seconds. passes.

#6 stays closed; this only tracks the remaining polish (private-registry push validation, chunked uploads, index push, image rm/prune, background processes, user selection).
