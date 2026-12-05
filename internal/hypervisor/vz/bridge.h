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
} PacaVZ;

static void paca_vz_set_error(char **error, NSString *message) {
    if (error != NULL) {
        const char *text = message != nil ? [message UTF8String] : "unknown error";
        *error = strdup(text != NULL ? text : "unknown error");
    }
}

static PacaVZ *paca_vz_create(const char *disk_path,
                              const char *nvram_path,
                              const char *hardware_base64,
                              const char *ecid_base64,
                              unsigned int cpu_count,
                              unsigned long long memory_size,
                              const char *network_mode,
                              const char *mac_address,
                              const char *shares_json,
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
            [[[VZDiskImageStorageDeviceAttachment alloc] initWithURL:diskURL
                                                            readOnly:NO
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

static void paca_vz_free(PacaVZ *vz) {
    if (vz == NULL) return;
    if (vz->vm != nil) [vz->vm release];
    if (vz->configuration != nil) [vz->configuration release];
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

#endif
