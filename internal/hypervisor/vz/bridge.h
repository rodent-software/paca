// Objective-C bridge for the subset of Virtualization.framework Paca owns.
// This file is included by bridge.go, so cgo compiles it with -x objective-c.
#ifndef PACA_VZ_BRIDGE_H
#define PACA_VZ_BRIDGE_H

#import <Foundation/Foundation.h>
#import <Virtualization/Virtualization.h>
#import <dispatch/dispatch.h>
#include <unistd.h>
#include <stdlib.h>
#include <string.h>

typedef struct PacaVZ {
    VZVirtualMachine *vm;
    VZVirtualMachineConfiguration *configuration;
    dispatch_queue_t queue;

    // Guest-initiated vsock listener used by Paca's user-mode network.
    VZVirtioSocketListener *socketListener;
    void *socketDelegate;
    NSMutableArray *pendingSocketFDs;
    NSObject *socketLock;
    dispatch_semaphore_t pendingSockets;
    unsigned int socketPort;
    int socketClosed;

    // Startup provisioning objects retained for the lifetime of the VM.
    NSObject *startOptions;
    NSObject *provisioningOptions;
} PacaVZ;

@interface PacaVZSocketDelegate : NSObject <VZVirtioSocketListenerDelegate>
@property (nonatomic, assign) PacaVZ *owner;
@end

@implementation PacaVZSocketDelegate

- (BOOL)listener:(VZVirtioSocketListener *)listener
    shouldAcceptNewConnection:(VZVirtioSocketConnection *)connection
          fromSocketDevice:(VZVirtioSocketDevice *)socketDevice {
    PacaVZ *vz = self.owner;
    if (vz == NULL || vz->socketLock == nil) return NO;
    int fd = dup(connection.fileDescriptor);
    if (fd < 0) return NO;
    @synchronized(vz->socketLock) {
        if (vz->socketClosed) {
            close(fd);
            return NO;
        }
        [vz->pendingSocketFDs addObject:@(fd)];
    }
    dispatch_semaphore_signal(vz->pendingSockets);
    return YES;
}

@end

static void paca_vz_set_error(char **error, NSString *message) {
    if (error != NULL) {
        const char *text = message != nil ? [message UTF8String] : "unknown error";
        *error = strdup(text != NULL ? text : "unknown error");
    }
}

#ifdef __arm64__
static PacaVZ *paca_vz_create(const char *disk_path,
                              const char *nvram_path,
                              const char *hardware_base64,
                              const char *ecid_base64,
                              unsigned int cpu_count,
                              unsigned long long memory_size,
                              const char *network_mode,
                              int network_fd,
                              const char *mac_address,
                              const char *shares_json,
                              int enable_graphics,
                              char **error) {
    @autoreleasepool {
        VZMacHardwareModel *hardware = nil;
        VZMacMachineIdentifier *identifier = nil;
        VZMacAuxiliaryStorage *auxiliary = nil;
        VZVirtualMachineConfiguration *configuration = nil;
        VZVirtualMachine *vm = nil;
        dispatch_queue_t queue = nil;

        NSString *hardwareText = [NSString stringWithUTF8String:hardware_base64];
        NSData *hardwareData = [[[NSData alloc] initWithBase64EncodedString:hardwareText options:0] autorelease];
        if (hardwareData == nil) {
            paca_vz_set_error(error, @"invalid hardware model data");
            return NULL;
        }
        hardware = [[[VZMacHardwareModel alloc] initWithDataRepresentation:hardwareData] autorelease];
        if (hardware == nil || ![hardware isSupported]) {
            paca_vz_set_error(error, @"hardware model is not supported by this host");
            return NULL;
        }

        NSString *ecidText = [NSString stringWithUTF8String:ecid_base64];
        NSData *ecidData = [[[NSData alloc] initWithBase64EncodedString:ecidText options:0] autorelease];
        if (ecidData == nil) {
            paca_vz_set_error(error, @"invalid machine identifier data");
            return NULL;
        }
        identifier = [[[VZMacMachineIdentifier alloc] initWithDataRepresentation:ecidData] autorelease];
        if (identifier == nil) {
            paca_vz_set_error(error, @"invalid machine identifier data");
            return NULL;
        }

        NSURL *nvramURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:nvram_path]];
        auxiliary = [[[VZMacAuxiliaryStorage alloc] initWithURL:nvramURL] autorelease];
        if (auxiliary == nil) {
            paca_vz_set_error(error, @"could not open auxiliary storage");
            return NULL;
        }

        VZMacPlatformConfiguration *platform = [[[VZMacPlatformConfiguration alloc] init] autorelease];
        platform.hardwareModel = hardware;
        platform.machineIdentifier = identifier;
        platform.auxiliaryStorage = auxiliary;

        VZMacOSBootLoader *bootLoader = [[[VZMacOSBootLoader alloc] init] autorelease];
        configuration = [[VZVirtualMachineConfiguration alloc] init];
        configuration.bootLoader = bootLoader;
        configuration.platform = platform;
        configuration.CPUCount = cpu_count > 0 ? cpu_count : 4;
        configuration.memorySize = memory_size > 0 ? memory_size : (8ULL << 30);

        NSURL *diskURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:disk_path]];
        NSError *nativeError = nil;
        VZDiskImageStorageDeviceAttachment *attachment =
            [[[VZDiskImageStorageDeviceAttachment alloc]
                initWithURL:diskURL
                   readOnly:NO
                cachingMode:VZDiskImageCachingModeCached
          synchronizationMode:VZDiskImageSynchronizationModeFsync
                      error:&nativeError] autorelease];
        if (attachment == nil) {
            paca_vz_set_error(error, nativeError != nil ? [nativeError localizedDescription]
                                                         : @"could not attach disk");
            [configuration release];
            return NULL;
        }
        VZVirtioBlockDeviceConfiguration *block =
            [[[VZVirtioBlockDeviceConfiguration alloc] initWithAttachment:attachment] autorelease];
        configuration.storageDevices = @[block];

        VZVirtioEntropyDeviceConfiguration *entropy =
            [[[VZVirtioEntropyDeviceConfiguration alloc] init] autorelease];
        configuration.entropyDevices = @[entropy];

        VZVirtioSocketDeviceConfiguration *socket =
            [[[VZVirtioSocketDeviceConfiguration alloc] init] autorelease];
        configuration.socketDevices = @[socket];

        NSString *mode = [NSString stringWithUTF8String:network_mode != NULL ? network_mode : "none"];
        if ([mode isEqualToString:@"nat"] || [mode isEqualToString:@"filehandle"]) {
            VZVirtioNetworkDeviceConfiguration *network =
                [[[VZVirtioNetworkDeviceConfiguration alloc] init] autorelease];
            if ([mode isEqualToString:@"nat"]) {
                VZNATNetworkDeviceAttachment *nat =
                    [[[VZNATNetworkDeviceAttachment alloc] init] autorelease];
                network.attachment = nat;
            } else {
                if (network_fd < 0) {
                    paca_vz_set_error(error, @"file handle network attachment needs a datagram socket");
                    [configuration release];
                    return NULL;
                }
                int fd = dup(network_fd);
                if (fd < 0) {
                    paca_vz_set_error(error, @"could not duplicate the network socket");
                    [configuration release];
                    return NULL;
                }
                NSFileHandle *handle = [[[NSFileHandle alloc]
                    initWithFileDescriptor:fd closeOnDealloc:YES] autorelease];
                VZFileHandleNetworkDeviceAttachment *fileHandle =
                    [[[VZFileHandleNetworkDeviceAttachment alloc] initWithFileHandle:handle] autorelease];
                if (fileHandle == nil) {
                    paca_vz_set_error(error, @"could not create the file handle network attachment");
                    [configuration release];
                    return NULL;
                }
                network.attachment = fileHandle;
            }
            VZMACAddress *mac = [[[VZMACAddress alloc] initWithString:
                [NSString stringWithUTF8String:mac_address != NULL ? mac_address : ""]] autorelease];
            if (mac == nil) {
                paca_vz_set_error(error, @"invalid MAC address");
                [configuration release];
                return NULL;
            }
            network.MACAddress = mac;
            configuration.networkDevices = @[network];
        }

        if (shares_json != NULL && shares_json[0] != '\0') {
            NSData *sharesData = [[NSString stringWithUTF8String:shares_json]
                dataUsingEncoding:NSUTF8StringEncoding];
            NSError *sharesError = nil;
            NSArray *shares = [NSJSONSerialization JSONObjectWithData:sharesData
                                                               options:0
                                                                 error:&sharesError];
            if (shares == nil || ![shares isKindOfClass:[NSArray class]]) {
                paca_vz_set_error(error, sharesError != nil ? [sharesError localizedDescription]
                                                             : @"invalid shares description");
                [configuration release];
                return NULL;
            }
            NSMutableArray *devices = [NSMutableArray array];
            for (NSDictionary *share in shares) {
                if (![share isKindOfClass:[NSDictionary class]]) {
                    paca_vz_set_error(error, @"invalid share entry");
                    [configuration release];
                    return NULL;
                }
                NSString *host = share[@"host"];
                NSString *tag = share[@"tag"];
                NSNumber *readOnly = share[@"readOnly"];
                if (![host isKindOfClass:[NSString class]] || host.length == 0 ||
                    ![tag isKindOfClass:[NSString class]] || tag.length == 0) {
                    paca_vz_set_error(error, @"share host and tag are required");
                    [configuration release];
                    return NULL;
                }
                NSURL *shareURL = [NSURL fileURLWithPath:host];
                VZSharedDirectory *shared = [[[VZSharedDirectory alloc]
                    initWithURL:shareURL
                       readOnly:readOnly.boolValue] autorelease];
                VZSingleDirectoryShare *directoryShare =
                    [[[VZSingleDirectoryShare alloc] initWithDirectory:shared] autorelease];
                VZVirtioFileSystemDeviceConfiguration *filesystem =
                    [[[VZVirtioFileSystemDeviceConfiguration alloc] initWithTag:tag] autorelease];
                filesystem.share = directoryShare;
                [devices addObject:filesystem];
            }
            configuration.directorySharingDevices = devices;
        }

        if (enable_graphics) {
            VZMacGraphicsDeviceConfiguration *graphics =
                [[[VZMacGraphicsDeviceConfiguration alloc] init] autorelease];
            VZMacGraphicsDisplayConfiguration *display =
                [[[VZMacGraphicsDisplayConfiguration alloc]
                    initWithWidthInPixels:1920
                           heightInPixels:1080
                           pixelsPerInch:80] autorelease];
            graphics.displays = @[display];
            configuration.graphicsDevices = @[graphics];
        } else {
            configuration.graphicsDevices = @[];
        }
        configuration.keyboards = @[];
        configuration.pointingDevices = @[];
        configuration.audioDevices = @[];

        nativeError = nil;
        if (![configuration validateWithError:&nativeError]) {
            paca_vz_set_error(error, nativeError != nil ? [nativeError localizedDescription]
                                                         : @"invalid virtual machine configuration");
            [configuration release];
            return NULL;
        }

        queue = dispatch_queue_create("dev.paca.vz", DISPATCH_QUEUE_SERIAL);
        vm = [[VZVirtualMachine alloc] initWithConfiguration:configuration queue:queue];
        if (vm == nil) {
            paca_vz_set_error(error, @"could not create virtual machine");
            [configuration release];
            dispatch_release(queue);
            return NULL;
        }

        PacaVZ *wrapper = calloc(1, sizeof(PacaVZ));
        if (wrapper == NULL) {
            [vm release];
            [configuration release];
            dispatch_release(queue);
            paca_vz_set_error(error, @"out of memory");
            return NULL;
        }
        wrapper->vm = vm;
        wrapper->configuration = configuration;
        wrapper->queue = queue;
        return wrapper;
    }
}
#else
static PacaVZ *paca_vz_create(const char *disk_path,
                              const char *nvram_path,
                              const char *hardware_base64,
                              const char *ecid_base64,
                              unsigned int cpu_count,
                              unsigned long long memory_size,
                              const char *network_mode,
                              int network_fd,
                              const char *mac_address,
                              const char *shares_json,
                              int enable_graphics,
                              char **error) {
    (void)enable_graphics;
    (void)disk_path;
    (void)nvram_path;
    (void)hardware_base64;
    (void)ecid_base64;
    (void)cpu_count;
    (void)memory_size;
    (void)network_mode;
    (void)network_fd;
    (void)mac_address;
    (void)shares_json;
    paca_vz_set_error(error, @"macOS guests require Apple silicon; Virtualization.framework has no x86_64 macOS boot loader");
    return NULL;
}
#endif

static PacaVZ *paca_vz_create_linux(const char *kernel_path,
                                    const char *initramfs_path,
                                    const char *cmdline,
                                    const char *disk_path,
                                    const char *serial_path,
                                    unsigned int cpu_count,
                                    unsigned long long memory_size,
                                    const char *network_mode,
                                    const char *mac_address,
                                    const char *shares_json,
                                    char **error) {
    @autoreleasepool {
        if (kernel_path == NULL || kernel_path[0] == '\0') {
            paca_vz_set_error(error, @"Linux kernel path is required");
            return NULL;
        }

        NSURL *kernelURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:kernel_path]];
        VZLinuxBootLoader *bootLoader = [[[VZLinuxBootLoader alloc] initWithKernelURL:kernelURL] autorelease];
        if (bootLoader == nil) {
            paca_vz_set_error(error, @"could not create the Linux boot loader");
            return NULL;
        }
        if (cmdline != NULL) {
            bootLoader.commandLine = [NSString stringWithUTF8String:cmdline];
        }
        if (initramfs_path != NULL && initramfs_path[0] != '\0') {
            bootLoader.initialRamdiskURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:initramfs_path]];
        }

        VZVirtualMachineConfiguration *configuration = [[VZVirtualMachineConfiguration alloc] init];
        VZGenericPlatformConfiguration *platform = [[[VZGenericPlatformConfiguration alloc] init] autorelease];
        platform.machineIdentifier = [[[VZGenericMachineIdentifier alloc] init] autorelease];
        configuration.platform = platform;
        configuration.bootLoader = bootLoader;
        configuration.CPUCount = cpu_count > 0 ? cpu_count : 2;
        configuration.memorySize = memory_size > 0 ? memory_size : (512ULL << 20);

        NSMutableArray *storage = [NSMutableArray array];
        if (disk_path != NULL && disk_path[0] != '\0') {
            NSURL *diskURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:disk_path]];
            NSError *nativeError = nil;
            VZDiskImageStorageDeviceAttachment *attachment =
                [[[VZDiskImageStorageDeviceAttachment alloc] initWithURL:diskURL
                                                                readOnly:NO
                                                                   error:&nativeError] autorelease];
            if (attachment == nil) {
                paca_vz_set_error(error, nativeError != nil ? [nativeError localizedDescription]
                                                             : @"could not attach the scratch disk");
                [configuration release];
                return NULL;
            }
            VZVirtioBlockDeviceConfiguration *block =
                [[[VZVirtioBlockDeviceConfiguration alloc] initWithAttachment:attachment] autorelease];
            [storage addObject:block];
        }
        configuration.storageDevices = storage;

        VZVirtioEntropyDeviceConfiguration *entropy =
            [[[VZVirtioEntropyDeviceConfiguration alloc] init] autorelease];
        configuration.entropyDevices = @[entropy];

        VZVirtioSocketDeviceConfiguration *socket =
            [[[VZVirtioSocketDeviceConfiguration alloc] init] autorelease];
        configuration.socketDevices = @[socket];

        if (serial_path != NULL && serial_path[0] != '\0') {
            NSFileHandle *writeHandle = [NSFileHandle fileHandleForWritingAtPath:
                [NSString stringWithUTF8String:serial_path]];
            if (writeHandle != nil) {
                VZFileHandleSerialPortAttachment *attachment =
                    [[[VZFileHandleSerialPortAttachment alloc]
                        initWithFileHandleForReading:nil
                        fileHandleForWriting:writeHandle] autorelease];
                VZVirtioConsoleDeviceSerialPortConfiguration *serial =
                    [[[VZVirtioConsoleDeviceSerialPortConfiguration alloc] init] autorelease];
                serial.attachment = attachment;
                configuration.serialPorts = @[serial];
            }
        }

        NSString *mode = [NSString stringWithUTF8String:network_mode != NULL ? network_mode : "none"];
        if ([mode isEqualToString:@"nat"]) {
            VZNATNetworkDeviceAttachment *nat =
                [[[VZNATNetworkDeviceAttachment alloc] init] autorelease];
            VZVirtioNetworkDeviceConfiguration *network =
                [[[VZVirtioNetworkDeviceConfiguration alloc] init] autorelease];
            network.attachment = nat;
            VZMACAddress *mac = [[[VZMACAddress alloc] initWithString:
                [NSString stringWithUTF8String:mac_address != NULL ? mac_address : ""]] autorelease];
            if (mac == nil) {
                paca_vz_set_error(error, @"invalid MAC address");
                [configuration release];
                return NULL;
            }
            network.MACAddress = mac;
            configuration.networkDevices = @[network];
        }

        if (shares_json != NULL && shares_json[0] != '\0') {
            NSData *sharesData = [[NSString stringWithUTF8String:shares_json]
                dataUsingEncoding:NSUTF8StringEncoding];
            NSError *sharesError = nil;
            NSArray *shares = [NSJSONSerialization JSONObjectWithData:sharesData
                                                               options:0
                                                                 error:&sharesError];
            if (shares == nil || ![shares isKindOfClass:[NSArray class]]) {
                paca_vz_set_error(error, sharesError != nil ? [sharesError localizedDescription]
                                                             : @"invalid shares description");
                [configuration release];
                return NULL;
            }
            NSMutableArray *devices = [NSMutableArray array];
            for (NSDictionary *share in shares) {
                if (![share isKindOfClass:[NSDictionary class]]) {
                    paca_vz_set_error(error, @"invalid share entry");
                    [configuration release];
                    return NULL;
                }
                NSString *host = share[@"host"];
                NSString *tag = share[@"tag"];
                NSNumber *readOnly = share[@"readOnly"];
                if (![host isKindOfClass:[NSString class]] || host.length == 0 ||
                    ![tag isKindOfClass:[NSString class]] || tag.length == 0) {
                    paca_vz_set_error(error, @"share host and tag are required");
                    [configuration release];
                    return NULL;
                }
                NSURL *shareURL = [NSURL fileURLWithPath:host];
                VZSharedDirectory *shared = [[[VZSharedDirectory alloc]
                    initWithURL:shareURL
                       readOnly:readOnly.boolValue] autorelease];
                VZSingleDirectoryShare *directoryShare =
                    [[[VZSingleDirectoryShare alloc] initWithDirectory:shared] autorelease];
                VZVirtioFileSystemDeviceConfiguration *filesystem =
                    [[[VZVirtioFileSystemDeviceConfiguration alloc] initWithTag:tag] autorelease];
                filesystem.share = directoryShare;
                [devices addObject:filesystem];
            }
            configuration.directorySharingDevices = devices;
        }

        configuration.graphicsDevices = @[];
        configuration.audioDevices = @[];
        configuration.keyboards = @[];
        configuration.pointingDevices = @[];

        NSError *nativeError = nil;
        if (![configuration validateWithError:&nativeError]) {
            paca_vz_set_error(error, nativeError != nil ? [nativeError localizedDescription]
                                                         : @"invalid Linux virtual machine configuration");
            [configuration release];
            return NULL;
        }

        dispatch_queue_t queue = dispatch_queue_create("dev.paca.vz", DISPATCH_QUEUE_SERIAL);
        VZVirtualMachine *vm = [[VZVirtualMachine alloc] initWithConfiguration:configuration queue:queue];
        if (vm == nil) {
            paca_vz_set_error(error, @"could not create the Linux virtual machine");
            [configuration release];
            dispatch_release(queue);
            return NULL;
        }

        PacaVZ *wrapper = calloc(1, sizeof(PacaVZ));
        if (wrapper == NULL) {
            [vm release];
            [configuration release];
            dispatch_release(queue);
            paca_vz_set_error(error, @"out of memory");
            return NULL;
        }
        wrapper->vm = vm;
        wrapper->configuration = configuration;
        wrapper->queue = queue;
        return wrapper;
    }
}

static void paca_vz_close_listener(PacaVZ *vz) {
    if (vz == NULL) return;
    // Virtualization.framework has no API to remove a socket listener; the
    // device retains it until the VM is released. Marking our side closed is
    // enough, and the listener and delegate are released in paca_vz_free.
    if (vz->socketLock != nil) {
        @synchronized(vz->socketLock) {
            vz->socketClosed = YES;
            if (vz->pendingSocketFDs != nil) {
                for (NSNumber *fd in vz->pendingSocketFDs) {
                    close([fd intValue]);
                }
                [vz->pendingSocketFDs removeAllObjects];
            }
        }
    }
    if (vz->pendingSockets != NULL) {
        dispatch_semaphore_signal(vz->pendingSockets);
    }
}

static int paca_vz_listen(PacaVZ *vz, unsigned int port, char **error) {
    if (vz == NULL || vz->vm == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
    if (vz->socketListener != nil) {
        paca_vz_set_error(error, @"a guest socket listener is already active");
        return 1;
    }
    PacaVZSocketDelegate *delegate = [[PacaVZSocketDelegate alloc] init];
    delegate.owner = vz;
    VZVirtioSocketListener *listener = [[VZVirtioSocketListener alloc] init];
    listener.delegate = delegate;

    vz->socketLock = [[NSObject alloc] init];
    vz->pendingSocketFDs = [[NSMutableArray alloc] init];
    vz->pendingSockets = dispatch_semaphore_create(0);
    vz->socketClosed = NO;
    vz->socketPort = port;
    vz->socketListener = listener;
    vz->socketDelegate = delegate;

    // Virtualization.framework requires socket-device calls on the VM queue.
    dispatch_semaphore_t registered = dispatch_semaphore_create(0);
    __block char *failure = NULL;
    dispatch_async(vz->queue, ^{
        NSArray<VZSocketDevice *> *devices = vz->vm.socketDevices;
        if (devices.count == 0) {
            failure = strdup("virtual machine has no socket device");
        } else {
            VZVirtioSocketDevice *device = (VZVirtioSocketDevice *)devices.firstObject;
            [device setSocketListener:listener forPort:port];
        }
        dispatch_semaphore_signal(registered);
    });
    dispatch_semaphore_wait(registered, DISPATCH_TIME_FOREVER);
    dispatch_release(registered);
    if (failure != NULL) {
        if (error != NULL) *error = failure; else free(failure);
        if (vz->socketListener != nil) {
            [vz->socketListener release];
            vz->socketListener = nil;
        }
        if (vz->socketDelegate != nil) {
            [(id)vz->socketDelegate release];
            vz->socketDelegate = nil;
        }
        return 1;
    }
    return 0;
}

// Returns 0 for a connection, 1 for a timeout, and 2 when the listener is closed.
static int paca_vz_accept(PacaVZ *vz, int *out_fd, unsigned int timeout_ms, char **error) {
    if (vz == NULL || vz->pendingSockets == NULL) {
        paca_vz_set_error(error, @"virtual machine has no guest socket listener");
        return 2;
    }
    long wait = dispatch_semaphore_wait(vz->pendingSockets,
        dispatch_time(DISPATCH_TIME_NOW, (int64_t)timeout_ms * NSEC_PER_MSEC));
    if (wait != 0) {
        if (vz->socketClosed) return 2;
        return 1;
    }
    int fd = -1;
    @synchronized(vz->socketLock) {
        if (vz->pendingSocketFDs.count > 0) {
            fd = [(NSNumber *)[vz->pendingSocketFDs objectAtIndex:0] intValue];
            [vz->pendingSocketFDs removeObjectAtIndex:0];
        }
    }
    if (fd < 0) {
        if (vz->socketClosed) return 2;
        return 1;
    }
    if (out_fd != NULL) {
        *out_fd = fd;
    } else {
        close(fd);
    }
    return 0;
}

static void paca_vz_free(PacaVZ *vz) {
    if (vz == NULL) return;
    paca_vz_close_listener(vz);
    if (vz->pendingSocketFDs != nil) [vz->pendingSocketFDs release];
    if (vz->socketLock != nil) [vz->socketLock release];
    if (vz->pendingSockets != NULL) dispatch_release(vz->pendingSockets);
    if (vz->vm != nil) [vz->vm release];
    if (vz->configuration != nil) [vz->configuration release];
    if (vz->socketListener != nil) [vz->socketListener release];
    if (vz->socketDelegate != nil) [(id)vz->socketDelegate release];
    if (vz->startOptions != nil) [vz->startOptions release];
    if (vz->provisioningOptions != nil) [vz->provisioningOptions release];
    if (vz->queue != NULL) dispatch_release(vz->queue);
    free(vz);
}

static int paca_vz_start(PacaVZ *vz, char **error) {
    if (vz == NULL || vz->vm == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
    dispatch_semaphore_t semaphore = dispatch_semaphore_create(0);
    __block char *failure = NULL;
    dispatch_async(vz->queue, ^{
        [vz->vm startWithCompletionHandler:^(NSError *nativeError) {
            if (nativeError != nil) {
                failure = strdup([[nativeError localizedDescription] UTF8String]);
            }
            dispatch_semaphore_signal(semaphore);
        }];
    });
    dispatch_semaphore_wait(semaphore, DISPATCH_TIME_FOREVER);
    dispatch_release(semaphore);
    if (failure != NULL) {
        if (error != NULL) *error = failure; else free(failure);
        return 1;
    }
    return 0;
}

static int paca_vz_start_with_provisioning(PacaVZ *vz,
                                             const char *full_name,
                                             const char *username,
                                             const char *password,
                                             char **error) {
    if (vz == NULL || vz->vm == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
#if defined(__arm64__)
    if (@available(macOS 27.0, *)) {
        dispatch_semaphore_t semaphore = dispatch_semaphore_create(0);
        __block char *failure = NULL;
        dispatch_async(vz->queue, ^{
            @autoreleasepool {
                VZMacGuestProvisioningOptions *provisioning =
                    [[VZMacGuestProvisioningOptions alloc] init];
                provisioning.fullName = [NSString stringWithUTF8String:full_name != NULL ? full_name : "Paca Admin"];
                provisioning.username = [NSString stringWithUTF8String:username != NULL ? username : "admin"];
                provisioning.password = [NSString stringWithUTF8String:password != NULL ? password : "admin"];
                provisioning.enablesRemoteLogin = YES;
                provisioning.logsInAutomatically = NO;

                NSError *validationError = nil;
                if (![provisioning validateWithError:&validationError]) {
                    failure = strdup(validationError != nil
                        ? [[validationError localizedDescription] UTF8String]
                        : "invalid macOS guest provisioning options");
                    [provisioning release];
                    dispatch_semaphore_signal(semaphore);
                    return;
                }
                VZMacOSVirtualMachineStartOptions *options =
                    [[VZMacOSVirtualMachineStartOptions alloc] init];
                NSError *setError = nil;
                if (![options setGuestProvisioningOptions:provisioning error:&setError]) {
                    failure = strdup(setError != nil
                        ? [[setError localizedDescription] UTF8String]
                        : "could not set macOS guest provisioning options");
                    [options release];
                    [provisioning release];
                    dispatch_semaphore_signal(semaphore);
                    return;
                }
                if (vz->startOptions != nil) [vz->startOptions release];
                if (vz->provisioningOptions != nil) [vz->provisioningOptions release];
                vz->startOptions = options;
                vz->provisioningOptions = provisioning;
                [vz->vm startWithOptions:options completionHandler:^(NSError *nativeError) {
                    @autoreleasepool {
                        if (nativeError != nil) {
                            failure = strdup([[nativeError localizedDescription] UTF8String]);
                        }
                    }
                    dispatch_semaphore_signal(semaphore);
                }];
            }
        });
        dispatch_semaphore_wait(semaphore, DISPATCH_TIME_FOREVER);
        dispatch_release(semaphore);
        if (failure != NULL) {
            if (error != NULL) *error = failure; else free(failure);
            return 1;
        }
        return 0;
    }
#endif
    paca_vz_set_error(error, @"macOS guest provisioning is not supported by this host (requires macOS 27 or newer on Apple silicon)");
    return 1;
}

static int paca_vz_stop(PacaVZ *vz, char **error) {
    if (vz == NULL || vz->vm == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
    dispatch_semaphore_t semaphore = dispatch_semaphore_create(0);
    __block char *failure = NULL;
    dispatch_async(vz->queue, ^{
        [vz->vm stopWithCompletionHandler:^(NSError *nativeError) {
            if (nativeError != nil) {
                failure = strdup([[nativeError localizedDescription] UTF8String]);
            }
            dispatch_semaphore_signal(semaphore);
        }];
    });
    dispatch_semaphore_wait(semaphore, DISPATCH_TIME_FOREVER);
    dispatch_release(semaphore);
    if (failure != NULL) {
        if (error != NULL) *error = failure; else free(failure);
        return 1;
    }
    return 0;
}

static int paca_vz_validate_save_restore(PacaVZ *vz, char **error) {
    if (vz == NULL || vz->configuration == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
#if defined(__arm64__)
    if (@available(macOS 14.0, *)) {
        NSError *nativeError = nil;
        if (![vz->configuration validateSaveRestoreSupportWithError:&nativeError]) {
            paca_vz_set_error(error, nativeError != nil ? [nativeError localizedDescription]
                                                         : @"virtual machine configuration is not savable");
            return 1;
        }
        return 0;
    }
#endif
    paca_vz_set_error(error, @"virtual machine save/restore requires macOS 14 or newer on Apple silicon");
    return 1;
}

static int paca_vz_pause(PacaVZ *vz, char **error) {
    if (vz == NULL || vz->vm == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
    dispatch_semaphore_t semaphore = dispatch_semaphore_create(0);
    __block char *failure = NULL;
    dispatch_async(vz->queue, ^{
        [vz->vm pauseWithCompletionHandler:^(NSError *nativeError) {
            if (nativeError != nil) {
                failure = strdup([[nativeError localizedDescription] UTF8String]);
            }
            dispatch_semaphore_signal(semaphore);
        }];
    });
    dispatch_semaphore_wait(semaphore, DISPATCH_TIME_FOREVER);
    dispatch_release(semaphore);
    if (failure != NULL) {
        if (error != NULL) *error = failure; else free(failure);
        return 1;
    }
    return 0;
}

static int paca_vz_resume(PacaVZ *vz, char **error) {
    if (vz == NULL || vz->vm == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
    dispatch_semaphore_t semaphore = dispatch_semaphore_create(0);
    __block char *failure = NULL;
    dispatch_async(vz->queue, ^{
        [vz->vm resumeWithCompletionHandler:^(NSError *nativeError) {
            if (nativeError != nil) {
                failure = strdup([[nativeError localizedDescription] UTF8String]);
            }
            dispatch_semaphore_signal(semaphore);
        }];
    });
    dispatch_semaphore_wait(semaphore, DISPATCH_TIME_FOREVER);
    dispatch_release(semaphore);
    if (failure != NULL) {
        if (error != NULL) *error = failure; else free(failure);
        return 1;
    }
    return 0;
}

static int paca_vz_save_state(PacaVZ *vz, const char *save_path, char **error) {
    if (vz == NULL || vz->vm == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
    if (save_path == NULL || save_path[0] == '\0') {
        paca_vz_set_error(error, @"save state path is required");
        return 1;
    }
#if defined(__arm64__)
    if (@available(macOS 14.0, *)) {
        dispatch_semaphore_t semaphore = dispatch_semaphore_create(0);
        __block char *failure = NULL;
        dispatch_async(vz->queue, ^{
            NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:save_path]];
            [vz->vm saveMachineStateToURL:url completionHandler:^(NSError *nativeError) {
                if (nativeError != nil) {
                    failure = strdup([[nativeError localizedDescription] UTF8String]);
                }
                dispatch_semaphore_signal(semaphore);
            }];
        });
        dispatch_semaphore_wait(semaphore, DISPATCH_TIME_FOREVER);
        dispatch_release(semaphore);
        if (failure != NULL) {
            if (error != NULL) *error = failure; else free(failure);
            return 1;
        }
        return 0;
    }
#endif
    paca_vz_set_error(error, @"virtual machine save/restore requires macOS 14 or newer on Apple silicon");
    return 1;
}

static int paca_vz_restore_state(PacaVZ *vz, const char *save_path, char **error) {
    if (vz == NULL || vz->vm == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
    if (save_path == NULL || save_path[0] == '\0') {
        paca_vz_set_error(error, @"snapshot state path is required");
        return 1;
    }
#if defined(__arm64__)
    if (@available(macOS 14.0, *)) {
        dispatch_semaphore_t semaphore = dispatch_semaphore_create(0);
        __block char *failure = NULL;
        dispatch_async(vz->queue, ^{
            NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:save_path]];
            [vz->vm restoreMachineStateFromURL:url completionHandler:^(NSError *nativeError) {
                if (nativeError != nil) {
                    failure = strdup([[nativeError localizedDescription] UTF8String]);
                }
                dispatch_semaphore_signal(semaphore);
            }];
        });
        dispatch_semaphore_wait(semaphore, DISPATCH_TIME_FOREVER);
        dispatch_release(semaphore);
        if (failure != NULL) {
            if (error != NULL) *error = failure; else free(failure);
            return 1;
        }
        return 0;
    }
#endif
    paca_vz_set_error(error, @"virtual machine save/restore requires macOS 14 or newer on Apple silicon");
    return 1;
}

static int paca_vz_connect(PacaVZ *vz, unsigned int port, int *out_fd, char **error) {
    if (vz == NULL || vz->vm == nil) {
        paca_vz_set_error(error, @"virtual machine is not initialized");
        return 1;
    }
    dispatch_semaphore_t semaphore = dispatch_semaphore_create(0);
    __block int result_fd = -1;
    __block char *failure = NULL;
    dispatch_async(vz->queue, ^{
        NSArray<VZSocketDevice *> *devices = vz->vm.socketDevices;
        if (devices.count == 0) {
            failure = strdup("virtual machine has no socket device");
            dispatch_semaphore_signal(semaphore);
            return;
        }
        VZVirtioSocketDevice *device = (VZVirtioSocketDevice *)devices.firstObject;
        [device connectToPort:port completionHandler:^(VZVirtioSocketConnection *connection, NSError *nativeError) {
            if (connection != nil) {
                result_fd = dup(connection.fileDescriptor);
                [connection close];
                if (result_fd < 0) {
                    failure = strdup("could not duplicate the vsock descriptor");
                }
            } else if (nativeError != nil) {
                failure = strdup([[nativeError localizedDescription] UTF8String]);
            } else {
                failure = strdup("guest did not accept the vsock connection");
            }
            dispatch_semaphore_signal(semaphore);
        }];
    });
    dispatch_semaphore_wait(semaphore, DISPATCH_TIME_FOREVER);
    dispatch_release(semaphore);
    if (failure != NULL) {
        if (error != NULL) *error = failure; else free(failure);
        return 1;
    }
    if (out_fd != NULL) *out_fd = result_fd;
    return 0;
}

static int paca_vz_state(PacaVZ *vz) {
    if (vz == NULL || vz->vm == nil) return 0;
    return (int)vz->vm.state;
}


#if defined(__arm64__)
static VZMacOSInstaller *paca_vz_active_installer = nil;

static int paca_vz_install_macos(const char *restore_image_path,
                                 const char *disk_path,
                                 const char *nvram_path,
                                 unsigned int cpu_count,
                                 unsigned long long memory_size,
                                 char **hardware_out,
                                 char **ecid_out,
                                 unsigned int *cpu_out,
                                 unsigned long long *memory_out,
                                 char **error) {
    @autoreleasepool {
        if (restore_image_path == NULL || restore_image_path[0] == '\0' ||
            disk_path == NULL || disk_path[0] == '\0' ||
            nvram_path == NULL || nvram_path[0] == '\0') {
            paca_vz_set_error(error, @"restore image, disk and NVRAM paths are required");
            return 1;
        }

        NSURL *restoreURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:restore_image_path]];
        NSURL *diskURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:disk_path]];
        NSURL *nvramURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:nvram_path]];

        dispatch_semaphore_t loadSemaphore = dispatch_semaphore_create(0);
        __block VZMacOSConfigurationRequirements *requirements = nil;
        __block char *loadFailure = NULL;
        [VZMacOSRestoreImage loadFileURL:restoreURL
                      completionHandler:^(VZMacOSRestoreImage *restoreImage, NSError *nativeError) {
            @autoreleasepool {
                if (restoreImage == nil) {
                    NSString *message = nativeError != nil
                        ? [nativeError localizedDescription]
                        : @"could not load macOS restore image";
                    loadFailure = strdup([message UTF8String]);
                } else if (!restoreImage.isSupported) {
                    loadFailure = strdup("macOS restore image is not supported by this host");
                } else {
                    VZMacOSConfigurationRequirements *supported = restoreImage.mostFeaturefulSupportedConfiguration;
                    if (supported == nil) {
                        loadFailure = strdup("macOS restore image has no supported configuration on this host");
                    } else {
                        requirements = [supported retain];
                    }
                }
            }
            dispatch_semaphore_signal(loadSemaphore);
        }];
        dispatch_semaphore_wait(loadSemaphore, DISPATCH_TIME_FOREVER);
        dispatch_release(loadSemaphore);
        if (loadFailure != NULL) {
            if (requirements != nil) [requirements release];
            if (error != NULL) *error = loadFailure; else free(loadFailure);
            return 1;
        }
        if (requirements == nil) {
            paca_vz_set_error(error, @"macOS restore image has no supported configuration on this host");
            return 1;
        }

        VZMacHardwareModel *hardware = requirements.hardwareModel;
        if (hardware == nil || !hardware.isSupported) {
            [requirements release];
            paca_vz_set_error(error, @"macOS hardware model is not supported by this host");
            return 1;
        }

        NSUInteger minimumCPU = requirements.minimumSupportedCPUCount;
        uint64_t minimumMemory = requirements.minimumSupportedMemorySize;
        unsigned int cpu = cpu_count;
        if ((NSUInteger)cpu < minimumCPU) cpu = (unsigned int)minimumCPU;
        if (cpu == 0) cpu = 4;
        unsigned long long memory = memory_size;
        if (memory < minimumMemory) memory = minimumMemory;
        if (memory == 0) memory = (8ULL << 30);

        VZMacMachineIdentifier *identifier = [[[VZMacMachineIdentifier alloc] init] autorelease];
        if (identifier == nil) {
            [requirements release];
            paca_vz_set_error(error, @"could not create a Mac machine identifier");
            return 1;
        }

        NSError *nativeError = nil;
        VZMacAuxiliaryStorage *auxiliary =
            [[[VZMacAuxiliaryStorage alloc] initCreatingStorageAtURL:nvramURL
                                                         hardwareModel:hardware
                                                               options:VZMacAuxiliaryStorageInitializationOptionAllowOverwrite
                                                                 error:&nativeError] autorelease];
        if (auxiliary == nil) {
            [requirements release];
            paca_vz_set_error(error, nativeError != nil
                ? [nativeError localizedDescription]
                : @"could not create the Mac auxiliary storage");
            return 1;
        }

        VZMacPlatformConfiguration *platform = [[[VZMacPlatformConfiguration alloc] init] autorelease];
        platform.hardwareModel = hardware;
        platform.machineIdentifier = identifier;
        platform.auxiliaryStorage = auxiliary;

        VZMacOSBootLoader *bootLoader = [[[VZMacOSBootLoader alloc] init] autorelease];
        VZVirtualMachineConfiguration *configuration = [[[VZVirtualMachineConfiguration alloc] init] autorelease];
        configuration.bootLoader = bootLoader;
        configuration.platform = platform;
        configuration.CPUCount = cpu;
        configuration.memorySize = memory;

        nativeError = nil;
        VZDiskImageStorageDeviceAttachment *attachment =
            [[[VZDiskImageStorageDeviceAttachment alloc]
                initWithURL:diskURL
                   readOnly:NO
                cachingMode:VZDiskImageCachingModeCached
          synchronizationMode:VZDiskImageSynchronizationModeFsync
                      error:&nativeError] autorelease];
        if (attachment == nil) {
            [requirements release];
            paca_vz_set_error(error, nativeError != nil
                ? [nativeError localizedDescription]
                : @"could not attach the macOS disk");
            return 1;
        }
        VZVirtioBlockDeviceConfiguration *block =
            [[[VZVirtioBlockDeviceConfiguration alloc] initWithAttachment:attachment] autorelease];
        configuration.storageDevices = @[block];
        VZVirtioEntropyDeviceConfiguration *entropy =
            [[[VZVirtioEntropyDeviceConfiguration alloc] init] autorelease];
        configuration.entropyDevices = @[entropy];
        configuration.graphicsDevices = @[];
        configuration.audioDevices = @[];
        configuration.keyboards = @[];
        configuration.pointingDevices = @[];

        nativeError = nil;
        if (![configuration validateWithError:&nativeError]) {
            [requirements release];
            paca_vz_set_error(error, nativeError != nil
                ? [nativeError localizedDescription]
                : @"invalid macOS installer virtual machine configuration");
            return 1;
        }

        dispatch_queue_t queue = dispatch_queue_create("dev.paca.vz.install", DISPATCH_QUEUE_SERIAL);
        VZVirtualMachine *vm = [[[VZVirtualMachine alloc] initWithConfiguration:configuration queue:queue] autorelease];
        if (vm == nil) {
            dispatch_release(queue);
            [requirements release];
            paca_vz_set_error(error, @"could not create the macOS installer virtual machine");
            return 1;
        }

        dispatch_semaphore_t installSemaphore = dispatch_semaphore_create(0);
        __block char *installFailure = NULL;
        dispatch_async(queue, ^{
            @autoreleasepool {
                VZMacOSInstaller *installer =
                    [[VZMacOSInstaller alloc] initWithVirtualMachine:vm restoreImageURL:restoreURL];
                @synchronized([VZMacOSInstaller class]) {
                    paca_vz_active_installer = installer;
                }
                [installer installWithCompletionHandler:^(NSError *installError) {
                    @autoreleasepool {
                        if (installError != nil) {
                            installFailure = strdup([[installError localizedDescription] UTF8String]);
                        }
                    }
                    @synchronized([VZMacOSInstaller class]) {
                        if (paca_vz_active_installer == installer) {
                            paca_vz_active_installer = nil;
                        }
                    }
                    [installer release];
                    dispatch_semaphore_signal(installSemaphore);
                }];
            }
        });
        dispatch_semaphore_wait(installSemaphore, DISPATCH_TIME_FOREVER);
        dispatch_release(installSemaphore);
        dispatch_release(queue);
        if (installFailure != NULL) {
            [requirements release];
            if (error != NULL) *error = installFailure; else free(installFailure);
            return 1;
        }

        NSString *hardwareText = [hardware.dataRepresentation base64EncodedStringWithOptions:0];
        NSString *ecidText = [identifier.dataRepresentation base64EncodedStringWithOptions:0];
        if (hardwareText == nil || ecidText == nil) {
            [requirements release];
            paca_vz_set_error(error, @"could not encode the Mac hardware model or machine identifier");
            return 1;
        }
        if (hardware_out != NULL) *hardware_out = strdup([hardwareText UTF8String]);
        if (ecid_out != NULL) *ecid_out = strdup([ecidText UTF8String]);
        if (cpu_out != NULL) *cpu_out = cpu;
        if (memory_out != NULL) *memory_out = memory;
        [requirements release];
        return 0;
    }
}
#else
static int paca_vz_install_macos(const char *restore_image_path,
                                 const char *disk_path,
                                 const char *nvram_path,
                                 unsigned int cpu_count,
                                 unsigned long long memory_size,
                                 char **hardware_out,
                                 char **ecid_out,
                                 unsigned int *cpu_out,
                                 unsigned long long *memory_out,
                                 char **error) {
    (void)restore_image_path;
    (void)disk_path;
    (void)nvram_path;
    (void)cpu_count;
    (void)memory_size;
    (void)hardware_out;
    (void)ecid_out;
    (void)cpu_out;
    (void)memory_out;
    paca_vz_set_error(error, @"macOS restore image installation requires Apple silicon");
    return 1;
}
#endif

static void paca_vz_cancel_macos_install(void) {
#if defined(__arm64__)
    @autoreleasepool {
        @synchronized([VZMacOSInstaller class]) {
            if (paca_vz_active_installer != nil) {
                [paca_vz_active_installer.progress cancel];
            }
        }
    }
#endif
}

#endif
