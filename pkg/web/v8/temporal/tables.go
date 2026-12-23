package temporal

// Tables from ICU 4X and CLDR (Unicode License): lengths of the months of the
// lunar calendars, and the time zone names with their primary names.

var ummAlQura = []lunarYear{
	{-31826, 0x555, 0}, {-31472, 0x2ab, 0}, {-31118, 0x937, 0}, {-30763, 0x2b6, 0}, {-30409, 0x576, 0}, {-30054, 0x36c, 0}, {-29700, 0xb55, 0}, {-29345, 0xaaa, 0},
	{-28991, 0x956, 0}, {-28637, 0x49e, 0}, {-28283, 0x95d, 0}, {-27928, 0x2ba, 0}, {-27574, 0x5b5, 0}, {-27219, 0x3aa, 0}, {-26865, 0xb4b, 0}, {-26510, 0xa96, 0},
	{-26156, 0x52e, 0}, {-25802, 0x2ad, 0}, {-25448, 0x56d, 0}, {-25093, 0xb5a, 0}, {-24738, 0x752, 0}, {-24384, 0xf25, 0}, {-24029, 0xe8a, 0}, {-23675, 0xd16, 0},
	{-23321, 0xa56, 0}, {-22967, 0xab5, 0}, {-22612, 0x6b4, 0}, {-22258, 0xda9, 0}, {-21903, 0xb92, 0}, {-21549, 0xb25, 0}, {-21195, 0x64b, 0}, {-20841, 0xa9b, 0},
	{-20486, 0x35a, 0}, {-20132, 0x6d9, 0}, {-19777, 0x5d4, 0}, {-19423, 0xda5, 0}, {-19068, 0xd4a, 0}, {-18714, 0xa95, 0}, {-18360, 0x536, 0}, {-18006, 0x975, 0},
	{-17651, 0x2f4, 0}, {-17297, 0x6e9, 0}, {-16942, 0x6d4, 0}, {-16588, 0x6a9, 0}, {-16234, 0x535, 0}, {-15880, 0x25d, 0}, {-15526, 0x4bd, 0}, {-15171, 0x9ba, 0},
	{-14816, 0x3b4, 0}, {-14462, 0xb69, 0}, {-14107, 0xb2a, 0}, {-13753, 0xa55, 0}, {-13399, 0x4ad, 0}, {-13045, 0xa5d, 0}, {-12690, 0x2da, 0}, {-12336, 0x6d9, 0},
	{-11981, 0xeaa, 0}, {-11626, 0xe94, 0}, {-11272, 0xd2a, 0}, {-10918, 0xc56, 0}, {-10564, 0x4ae, 0}, {-10210, 0xa6d, 0}, {-9855, 0x56a, 0}, {-9501, 0xd55, 0},
	{-9146, 0xd4a, 0}, {-8792, 0xa93, 0}, {-8438, 0x52b, 0}, {-8084, 0xa5b, 0}, {-7729, 0x53a, 0}, {-7375, 0x6b5, 0}, {-7020, 0xea9, 0}, {-6665, 0xd52, 0},
	{-6311, 0xd29, 0}, {-5957, 0xa55, 0}, {-5603, 0x4ad, 0}, {-5249, 0x56d, 0}, {-4894, 0xaea, 0}, {-4539, 0x6e4, 0}, {-4185, 0xed1, 0}, {-3830, 0xda2, 0},
	{-3476, 0xaaa, 0}, {-3122, 0x95a, 0}, {-2768, 0x2da, 0}, {-2414, 0x5b9, 0}, {-2059, 0xbb2, 0}, {-1704, 0x764, 0}, {-1350, 0x6c9, 0}, {-996, 0x555, 0},
	{-642, 0x2ab, 0}, {-288, 0x4db, 0}, {67, 0xaba, 0}, {422, 0x5b4, 0}, {776, 0xda9, 0}, {1131, 0xd52, 0}, {1485, 0xaa5, 0}, {1839, 0x92d, 0},
	{2193, 0x26d, 0}, {2547, 0x8ed, 0}, {2902, 0x2da, 0}, {3256, 0xad5, 0}, {3611, 0xaa5, 0}, {3965, 0xa4b, 0}, {4319, 0x497, 0}, {4673, 0x937, 0},
	{5028, 0x2b6, 0}, {5382, 0x975, 0}, {5737, 0xd69, 0}, {6092, 0xd52, 0}, {6446, 0xc95, 0}, {6800, 0x92b, 0}, {7154, 0x25b, 0}, {7508, 0x4db, 0},
	{7863, 0x9d5, 0}, {8218, 0x5d2, 0}, {8572, 0xda5, 0}, {8927, 0xd4a, 0}, {9281, 0xa95, 0}, {9635, 0x54d, 0}, {9989, 0xaad, 0}, {10344, 0x3aa, 0},
	{10698, 0xbd2, 0}, {11053, 0xbc4, 0}, {11407, 0xb89, 0}, {11761, 0xa95, 0}, {12115, 0x52d, 0}, {12469, 0x5ad, 0}, {12824, 0xb6a, 0}, {13179, 0x6d4, 0},
	{13533, 0xdc9, 0}, {13888, 0xd92, 0}, {14242, 0xaa6, 0}, {14596, 0x956, 0}, {14950, 0x2ae, 0}, {15304, 0x56d, 0}, {15659, 0x36a, 0}, {16013, 0xb55, 0},
	{16368, 0xaaa, 0}, {16722, 0x94d, 0}, {17076, 0x49d, 0}, {17430, 0x95d, 0}, {17785, 0x2ba, 0}, {18139, 0x5b5, 0}, {18494, 0x5aa, 0}, {18848, 0xd55, 0},
	{19203, 0xa9a, 0}, {19557, 0x92e, 0}, {19911, 0x26e, 0}, {20265, 0x55d, 0}, {20620, 0xada, 0}, {20975, 0x6d4, 0}, {21329, 0x6a5, 0}, {21683, 0xb27, 0},
	{22038, 0xa4d, 0}, {22392, 0x4ad, 0}, {22746, 0x56d, 0}, {23101, 0xb5a, 0}, {23456, 0x754, 0}, {23810, 0xf49, 0}, {24165, 0xe92, 0}, {24519, 0xd26, 0},
	{24873, 0xa56, 0}, {25227, 0x356, 0}, {25581, 0x6b5, 0}, {25936, 0xbaa, 0}, {26291, 0xb92, 0}, {26645, 0xb25, 0}, {26999, 0x68b, 0}, {27353, 0xa9b, 0},
	{27708, 0x55a, 0}, {28062, 0xada, 0}, {28417, 0x5b4, 0}, {28771, 0xda9, 0}, {29126, 0xb52, 0}, {29480, 0xa9a, 0}, {29834, 0x536, 0}, {30188, 0x276, 0},
	{30542, 0x575, 0}, {30897, 0xaf2, 0}, {31252, 0x6d4, 0}, {31606, 0x6a9, 0}, {31960, 0x555, 0}, {32314, 0x2ad, 0}, {32668, 0x4bd, 0}, {33023, 0x9ba, 0},
	{33378, 0x574, 0}, {33732, 0xb69, 0}, {34087, 0xb52, 0}, {34441, 0xa95, 0}, {34795, 0x52d, 0}, {35149, 0xa5d, 0}, {35504, 0x4da, 0}, {35858, 0xad9, 0},
	{36213, 0x6b2, 0}, {36567, 0xe95, 0}, {36922, 0xe2a, 0}, {37276, 0xc96, 0}, {37630, 0x92e, 0}, {37984, 0xaad, 0}, {38339, 0x56a, 0}, {38693, 0xd65, 0},
	{39048, 0xd4a, 0}, {39402, 0xd15, 0}, {39756, 0x62b, 0}, {40110, 0xc5b, 0}, {40465, 0x53a, 0}, {40819, 0x6b5, 0}, {41174, 0xdb2, 0}, {41529, 0xd64, 0},
	{41883, 0xd29, 0}, {42237, 0xa55, 0}, {42591, 0x4ad, 0}, {42945, 0x96d, 0}, {43300, 0xaea, 0}, {43655, 0x6e8, 0}, {44009, 0xed1, 0}, {44364, 0xda4, 0},
	{44718, 0xd4a, 0}, {45072, 0xa6a, 0}, {45426, 0x2da, 0}, {45780, 0x5b9, 0}, {46135, 0xb72, 0}, {46490, 0xb68, 0}, {46844, 0x6d1, 0}, {47198, 0x655, 0},
	{47552, 0x4ab, 0}, {47906, 0x95b, 0}, {48261, 0x2ba, 0}, {48615, 0x5b5, 0}, {48970, 0xda9, 0}, {49325, 0xd52, 0}, {49679, 0xca6, 0}, {50033, 0x94e, 0},
	{50387, 0x46e, 0}, {50741, 0x95d, 0}, {51096, 0x4da, 0}, {51450, 0xad5, 0}, {51805, 0xaaa, 0}, {52159, 0xa4d, 0}, {52513, 0x49b, 0}, {52867, 0x937, 0},
	{53222, 0x4b6, 0}, {53576, 0x975, 0}, {53931, 0xd6a, 0}, {54286, 0xd52, 0}, {54640, 0xaa5, 0}, {54994, 0x94b, 0}, {55348, 0x2ab, 0}, {55702, 0x55b, 0},
	{56057, 0xad9, 0}, {56412, 0x5d2, 0}, {56766, 0xdc5, 0}, {57121, 0xd92, 0}, {57475, 0xb25, 0}, {57829, 0x555, 0}, {58183, 0xab5, 0}, {58538, 0x5b4, 0},
	{58892, 0xba9, 0}, {59247, 0x7a2, 0}, {59601, 0x745, 0}, {59955, 0x593, 0}, {60309, 0xaab, 0}, {60664, 0x4d6, 0}, {61018, 0x9d6, 0}, {61373, 0x5d2, 0},
	{61727, 0xba5, 0}, {62082, 0xb4a, 0}, {62436, 0xa95, 0}, {62790, 0x4ad, 0}, {63144, 0x15d, 0}, {63498, 0x2dd, 0}, {63853, 0x9da, 0}, {64208, 0x5b4, 0},
	{64562, 0x5a9, 0}, {64916, 0x52d, 0}, {65270, 0x25b, 0}, {65624, 0x8b7, 0}, {65979, 0x176, 0}, {66333, 0x56d, 0}, {66688, 0xb6a, 0}, {67043, 0xaca, 0},
	{67397, 0xa96, 0}, {67751, 0x52b, 0}, {68105, 0x15b, 0}, {68459, 0x2bb, 0}, {68814, 0x5b6, 0}, {69169, 0xdaa, 0}, {69524, 0xb94, 0}, {69878, 0xd46, 0},
	{70232, 0xa8d, 0}, {70586, 0x52d, 0}, {70940, 0xa9d, 0}, {71295, 0x55a, 0}, {71649, 0x755, 0}, {72004, 0x749, 0}, {72358, 0xf13, 0}, {72713, 0xe4a, 0},
	{73067, 0xa96, 0}, {73421, 0x556, 0}, {73775, 0x6b5, 0}, {74130, 0xbaa, 0}, {74485, 0xb94, 0},
}

var qingYears = []lunarYear{
	{-25537, 0x16d2, 8}, {-25153, 0x752, 0}, {-24799, 0xea5, 0}, {-24444, 0x164a, 5}, {-24061, 0x64b, 0}, {-23707, 0xa9b, 0}, {-23352, 0x1556, 4}, {-22968, 0x56a, 0},
	{-22614, 0xb59, 0}, {-22259, 0x1752, 2}, {-21875, 0x752, 0}, {-21521, 0x1b25, 6},
}

var chinaYears = []lunarYear{
	{-21137, 0xb25, 0}, {-20783, 0xa4b, 0}, {-20429, 0x14ab, 5}, {-20045, 0x2ad, 0}, {-19691, 0x56b, 0}, {-19336, 0xb69, 2}, {-18952, 0xda9, 0}, {-18597, 0x1d92, 7},
	{-18213, 0xe92, 0}, {-17859, 0xd25, 0}, {-17505, 0x1a4d, 5}, {-17121, 0xa56, 0}, {-16767, 0x2b6, 0}, {-16413, 0x15b5, 4}, {-16028, 0x6d4, 0}, {-15674, 0xea9, 0},
	{-15319, 0x1e92, 2}, {-14935, 0xe92, 0}, {-14581, 0xd26, 6}, {-14198, 0x52b, 0}, {-13844, 0xa57, 0}, {-13489, 0x12b6, 5}, {-13105, 0xb5a, 0}, {-12750, 0x6d4, 0},
	{-12396, 0xec9, 3}, {-12012, 0x749, 0}, {-11658, 0x1693, 7}, {-11274, 0xa93, 0}, {-10920, 0x52b, 0}, {-10566, 0xa5b, 6}, {-10182, 0xaad, 0}, {-9827, 0x56a, 0},
	{-9473, 0x1b55, 4}, {-9088, 0xba4, 0}, {-8734, 0xb49, 0}, {-8380, 0x1a93, 2}, {-7996, 0xa95, 0}, {-7642, 0x152d, 7}, {-7258, 0x536, 0}, {-6904, 0xaad, 0},
	{-6549, 0x15aa, 5}, {-6165, 0x5b2, 0}, {-5811, 0xda5, 0}, {-5456, 0x1d4a, 3}, {-5072, 0xd4a, 0}, {-4718, 0xa95, 8}, {-4335, 0xa97, 0}, {-3980, 0x556, 0},
	{-3626, 0xab5, 6}, {-3242, 0xad5, 0}, {-2887, 0x6d2, 0}, {-2533, 0xea5, 4}, {-2149, 0xea5, 0}, {-1794, 0x64a, 0}, {-1441, 0xc97, 3}, {-1057, 0xa9b, 0},
	{-702, 0x155a, 7}, {-318, 0x56a, 0}, {36, 0xb69, 0}, {391, 0x1752, 5}, {775, 0xb52, 0}, {1129, 0xb25, 0}, {1483, 0x164b, 4}, {1867, 0xa4b, 0},
	{2221, 0x14ab, 8}, {2605, 0x2ad, 0}, {2959, 0x56d, 0}, {3314, 0xb69, 6}, {3698, 0xda9, 0}, {4053, 0xd92, 0}, {4407, 0x1d25, 4}, {4791, 0xd25, 0},
	{5145, 0x1a4d, 10}, {5529, 0xa56, 0}, {5883, 0x2b6, 0}, {6237, 0x5b5, 6}, {6621, 0x6d5, 0}, {6976, 0xea9, 0}, {7331, 0x1e92, 5}, {7715, 0xe92, 0},
	{8069, 0xd26, 0}, {8423, 0xa56, 3}, {8806, 0xa57, 0}, {9161, 0x14d6, 8}, {9545, 0x35a, 0}, {9899, 0x6d5, 0}, {10254, 0x16c9, 5}, {10638, 0x749, 0},
	{10992, 0x693, 0}, {11346, 0x152b, 4}, {11730, 0x52b, 0}, {12084, 0xa5b, 0}, {12439, 0x155a, 2}, {12823, 0x56a, 0}, {13177, 0x1b55, 7}, {13562, 0xba4, 0},
	{13916, 0xb49, 0}, {14270, 0x1a93, 5}, {14654, 0xa95, 0}, {15008, 0x52d, 0}, {15362, 0xaad, 4}, {15746, 0xab5, 0}, {16101, 0x15aa, 9}, {16485, 0x5d2, 0},
	{16839, 0xda5, 0}, {17194, 0x1d4a, 6}, {17578, 0xd4a, 0}, {17932, 0xc95, 0}, {18286, 0x152e, 4}, {18670, 0x556, 0}, {19024, 0xab5, 0}, {19379, 0x15b2, 2},
	{19763, 0x6d2, 0}, {20117, 0xea5, 6}, {20501, 0x725, 0}, {20855, 0x64b, 0}, {21209, 0xc97, 5}, {21593, 0xcab, 0}, {21948, 0x55a, 0}, {22302, 0xad6, 3},
	{22686, 0xb69, 0}, {23041, 0x1752, 11}, {23425, 0xb52, 0}, {23779, 0xb25, 0}, {24133, 0x1a4b, 6}, {24517, 0xa4b, 0}, {24871, 0x4ab, 0}, {25225, 0x55b, 5},
	{25609, 0x5ad, 0}, {25964, 0xb6a, 0}, {26319, 0x1b52, 2}, {26703, 0xd92, 0}, {27057, 0x1d25, 7}, {27441, 0xd25, 0}, {27795, 0xa55, 0}, {28149, 0x14ad, 5},
	{28533, 0x4b6, 0}, {28887, 0x5b5, 0}, {29242, 0xdaa, 3}, {29626, 0xec9, 0}, {29981, 0x1e92, 8}, {30365, 0xe92, 0}, {30719, 0xd26, 0}, {31073, 0xa56, 6},
	{31456, 0xa57, 0}, {31811, 0x556, 0}, {32165, 0x6d5, 4}, {32549, 0x755, 0}, {32904, 0x749, 0}, {33258, 0xe93, 3}, {33642, 0x693, 0}, {33996, 0x152b, 7},
	{34380, 0x52b, 0}, {34734, 0xa5b, 0}, {35089, 0x155a, 5}, {35473, 0x56a, 0}, {35827, 0xb65, 0}, {36182, 0x174a, 4}, {36566, 0xb4a, 0}, {36920, 0x1a95, 8},
	{37304, 0xa95, 0}, {37658, 0x52d, 0}, {38012, 0xaad, 6}, {38396, 0xab5, 0}, {38751, 0x5aa, 0}, {39105, 0xba5, 4}, {39489, 0xda5, 0}, {39844, 0xd4a, 0},
	{40198, 0x1c95, 3}, {40582, 0xc96, 0}, {40936, 0x194e, 7}, {41320, 0x556, 0}, {41674, 0xab5, 0}, {42029, 0x15b2, 5}, {42413, 0x6d2, 0}, {42767, 0xea5, 0},
	{43122, 0xe4a, 4}, {43505, 0x68b, 0}, {43859, 0xc97, 8}, {44243, 0x4ab, 0}, {44597, 0x55b, 0}, {44952, 0xad6, 6}, {45336, 0xb6a, 0}, {45691, 0x752, 0},
	{46045, 0x1725, 4}, {46429, 0xb45, 0}, {46783, 0xa8b, 0}, {47137, 0x149b, 2}, {47521, 0x4ab, 0}, {47875, 0x95b, 7}, {48259, 0x5ad, 0},
}

var koreaYears = []lunarYear{
	{-21137, 0xb25, 0}, {-20783, 0xa4b, 0}, {-20429, 0x129b, 5}, {-20045, 0xaad, 0}, {-19690, 0x56a, 0}, {-19336, 0xb69, 2}, {-18952, 0xba9, 0}, {-18597, 0x1b52, 7},
	{-18213, 0xd92, 0}, {-17859, 0xd25, 0}, {-17505, 0x1a4d, 5}, {-17121, 0x956, 0}, {-16767, 0x2b5, 0}, {-16413, 0x15ad, 4}, {-16028, 0x6d4, 0}, {-15674, 0xda9, 0},
	{-15319, 0x1d92, 2}, {-14935, 0xe92, 0}, {-14581, 0xd26, 6}, {-14198, 0x527, 0}, {-13844, 0xa57, 0}, {-13489, 0x12b6, 5}, {-13105, 0xada, 0}, {-12750, 0x6d4, 0},
	{-12396, 0xea9, 3}, {-12012, 0x749, 0}, {-11658, 0x1693, 7}, {-11274, 0xa93, 0}, {-10920, 0x52b, 0}, {-10566, 0xa5b, 6}, {-10182, 0x96d, 0}, {-9827, 0xb6a, 0},
	{-9472, 0x1b54, 4}, {-9088, 0xba4, 0}, {-8734, 0xb49, 0}, {-8380, 0x1a93, 2}, {-7996, 0xa95, 0}, {-7642, 0x152b, 7}, {-7258, 0x52d, 0}, {-6904, 0xaad, 0},
	{-6549, 0x156a, 5}, {-6165, 0xdb2, 0}, {-5810, 0xda4, 0}, {-5456, 0x1d49, 3}, {-5072, 0xd4a, 0}, {-4718, 0x1a95, 8}, {-4334, 0xa96, 0}, {-3980, 0x556, 0},
	{-3626, 0xab5, 6}, {-3242, 0xad5, 0}, {-2887, 0x6d2, 0}, {-2533, 0xea5, 4}, {-2149, 0xea5, 0}, {-1794, 0xe4a, 0}, {-1440, 0xc96, 3}, {-1057, 0xa9b, 0},
	{-702, 0x1556, 7}, {-318, 0x56a, 0}, {36, 0xb59, 0}, {391, 0x1752, 5}, {775, 0x752, 0}, {1129, 0x725, 0}, {1483, 0x164b, 4}, {1867, 0xa4b, 0},
	{2221, 0x12ab, 8}, {2605, 0x2ad, 0}, {2959, 0x56b, 0}, {3314, 0xb69, 6}, {3698, 0xda9, 0}, {4053, 0xd92, 0}, {4407, 0x1b25, 4}, {4791, 0xd25, 0},
	{5145, 0x1a4d, 10}, {5529, 0xa56, 0}, {5883, 0x2b6, 0}, {6237, 0x15ad, 6}, {6622, 0x6d4, 0}, {6976, 0xda9, 0}, {7331, 0x1d92, 5}, {7715, 0xe92, 0},
	{8069, 0xd26, 0}, {8423, 0xa56, 3}, {8806, 0xa57, 0}, {9161, 0x12b6, 8}, {9545, 0xb5a, 0}, {9900, 0x6d4, 0}, {10254, 0xec9, 5}, {10638, 0x749, 0},
	{10992, 0x693, 0}, {11346, 0x1527, 4}, {11730, 0x52b, 0}, {12084, 0xa5b, 0}, {12439, 0x155a, 2}, {12823, 0x36a, 0}, {13177, 0x1b55, 7}, {13562, 0xba4, 0},
	{13916, 0xb49, 0}, {14270, 0x1a93, 5}, {14654, 0xa95, 0}, {15008, 0x52d, 0}, {15362, 0xa5d, 3}, {15746, 0xaad, 0}, {16101, 0x15aa, 9}, {16485, 0x5d2, 0},
	{16839, 0xda5, 0}, {17194, 0x1d4a, 5}, {17578, 0xd4a, 0}, {17932, 0xa95, 0}, {18286, 0x152d, 4}, {18670, 0x556, 0}, {19024, 0xab5, 0}, {19379, 0x15aa, 2},
	{19763, 0x6d2, 0}, {20117, 0xea5, 6}, {20501, 0xea5, 0}, {20856, 0xe4a, 0}, {21210, 0xc96, 5}, {21593, 0xc9b, 0}, {21948, 0x55a, 0}, {22302, 0xad5, 3},
	{22686, 0xb69, 0}, {23041, 0x1752, 11}, {23425, 0x752, 0}, {23779, 0xb25, 0}, {24133, 0x164b, 6}, {24517, 0xa4b, 0}, {24871, 0x4ab, 0}, {25225, 0x55b, 5},
	{25609, 0x56d, 0}, {25964, 0xb69, 0}, {26319, 0x1b52, 2}, {26703, 0xd92, 0}, {27057, 0x1d25, 7}, {27441, 0xd25, 0}, {27795, 0xa4d, 0}, {28149, 0x14ad, 5},
	{28533, 0x2b6, 0}, {28887, 0x5b5, 0}, {29242, 0xda9, 3}, {29626, 0xea9, 0}, {29981, 0x1d92, 8}, {30365, 0xe92, 0}, {30719, 0xd26, 0}, {31073, 0xa56, 6},
	{31456, 0xa57, 0}, {31811, 0x4d6, 0}, {32165, 0x6b5, 4}, {32549, 0x6d5, 0}, {32904, 0xec9, 0}, {33259, 0xe92, 3}, {33642, 0x693, 0}, {33996, 0x152b, 7},
	{34380, 0x52b, 0}, {34734, 0xa5b, 0}, {35089, 0x155a, 5}, {35473, 0x56a, 0}, {35827, 0xb55, 0}, {36182, 0x1749, 4}, {36566, 0xb49, 0}, {36920, 0x1a93, 8},
	{37304, 0xa95, 0}, {37658, 0x52d, 0}, {38012, 0xaad, 6}, {38396, 0xab5, 0}, {38751, 0x5aa, 0}, {39105, 0xba5, 4}, {39489, 0xda5, 0}, {39844, 0xd4a, 0},
	{40198, 0x1a95, 3}, {40582, 0xc95, 0}, {40936, 0x152e, 7}, {41320, 0x556, 0}, {41674, 0xab5, 0}, {42029, 0x15b2, 5}, {42413, 0x6d2, 0}, {42767, 0xea5, 0},
	{43122, 0x1e4a, 4}, {43506, 0x64a, 0}, {43859, 0xc97, 8}, {44243, 0xcab, 0}, {44598, 0x55a, 0}, {44952, 0xad5, 6}, {45336, 0xb69, 0}, {45691, 0x752, 0},
	{46045, 0x16a5, 4}, {46429, 0xb25, 0}, {46783, 0x64b, 0}, {47137, 0x1497, 3}, {47521, 0x4ab, 0}, {47875, 0x55b, 7}, {48259, 0x5ad, 0},
}

// zoneNames lists the time zones, as NAME or NAME=PRIMARY.
const zoneNames = `Africa/Abidjan
Africa/Accra
Africa/Addis_Ababa
Africa/Algiers
Africa/Asmara
Africa/Asmera=Africa/Asmara
Africa/Bamako
Africa/Bangui
Africa/Banjul
Africa/Bissau
Africa/Blantyre
Africa/Brazzaville
Africa/Bujumbura
Africa/Cairo
Africa/Casablanca
Africa/Ceuta
Africa/Conakry
Africa/Dakar
Africa/Dar_es_Salaam
Africa/Djibouti
Africa/Douala
Africa/El_Aaiun
Africa/Freetown
Africa/Gaborone
Africa/Harare
Africa/Johannesburg
Africa/Juba
Africa/Kampala
Africa/Khartoum
Africa/Kigali
Africa/Kinshasa
Africa/Lagos
Africa/Libreville
Africa/Lome
Africa/Luanda
Africa/Lubumbashi
Africa/Lusaka
Africa/Malabo
Africa/Maputo
Africa/Maseru
Africa/Mbabane
Africa/Mogadishu
Africa/Monrovia
Africa/Nairobi
Africa/Ndjamena
Africa/Niamey
Africa/Nouakchott
Africa/Ouagadougou
Africa/Porto-Novo
Africa/Sao_Tome
Africa/Timbuktu=Africa/Bamako
Africa/Tripoli
Africa/Tunis
Africa/Windhoek
America/Adak
America/Anchorage
America/Anguilla
America/Antigua
America/Araguaina
America/Argentina/Buenos_Aires
America/Argentina/Catamarca
America/Argentina/ComodRivadavia=America/Argentina/Catamarca
America/Argentina/Cordoba
America/Argentina/Jujuy
America/Argentina/La_Rioja
America/Argentina/Mendoza
America/Argentina/Rio_Gallegos
America/Argentina/Salta
America/Argentina/San_Juan
America/Argentina/San_Luis
America/Argentina/Tucuman
America/Argentina/Ushuaia
America/Aruba
America/Asuncion
America/Atikokan
America/Atka=America/Adak
America/Bahia
America/Bahia_Banderas
America/Barbados
America/Belem
America/Belize
America/Blanc-Sablon
America/Boa_Vista
America/Bogota
America/Boise
America/Buenos_Aires=America/Argentina/Buenos_Aires
America/Cambridge_Bay
America/Campo_Grande
America/Cancun
America/Caracas
America/Catamarca=America/Argentina/Catamarca
America/Cayenne
America/Cayman
America/Chicago
America/Chihuahua
America/Ciudad_Juarez
America/Coral_Harbour=America/Atikokan
America/Cordoba=America/Argentina/Cordoba
America/Costa_Rica
America/Coyhaique
America/Creston
America/Cuiaba
America/Curacao
America/Danmarkshavn
America/Dawson
America/Dawson_Creek
America/Denver
America/Detroit
America/Dominica
America/Edmonton
America/Eirunepe
America/El_Salvador
America/Ensenada=America/Tijuana
America/Fort_Nelson
America/Fort_Wayne=America/Indiana/Indianapolis
America/Fortaleza
America/Glace_Bay
America/Godthab=America/Nuuk
America/Goose_Bay
America/Grand_Turk
America/Grenada
America/Guadeloupe
America/Guatemala
America/Guayaquil
America/Guyana
America/Halifax
America/Havana
America/Hermosillo
America/Indiana/Indianapolis
America/Indiana/Knox
America/Indiana/Marengo
America/Indiana/Petersburg
America/Indiana/Tell_City
America/Indiana/Vevay
America/Indiana/Vincennes
America/Indiana/Winamac
America/Indianapolis=America/Indiana/Indianapolis
America/Inuvik
America/Iqaluit
America/Jamaica
America/Jujuy=America/Argentina/Jujuy
America/Juneau
America/Kentucky/Louisville
America/Kentucky/Monticello
America/Knox_IN=America/Indiana/Knox
America/Kralendijk
America/La_Paz
America/Lima
America/Los_Angeles
America/Louisville=America/Kentucky/Louisville
America/Lower_Princes
America/Maceio
America/Managua
America/Manaus
America/Marigot
America/Martinique
America/Matamoros
America/Mazatlan
America/Mendoza=America/Argentina/Mendoza
America/Menominee
America/Merida
America/Metlakatla
America/Mexico_City
America/Miquelon
America/Moncton
America/Monterrey
America/Montevideo
America/Montreal=America/Toronto
America/Montserrat
America/Nassau
America/New_York
America/Nipigon=America/Toronto
America/Nome
America/Noronha
America/North_Dakota/Beulah
America/North_Dakota/Center
America/North_Dakota/New_Salem
America/Nuuk
America/Ojinaga
America/Panama
America/Pangnirtung=America/Iqaluit
America/Paramaribo
America/Phoenix
America/Port-au-Prince
America/Port_of_Spain
America/Porto_Acre=America/Rio_Branco
America/Porto_Velho
America/Puerto_Rico
America/Punta_Arenas
America/Rainy_River=America/Winnipeg
America/Rankin_Inlet
America/Recife
America/Regina
America/Resolute
America/Rio_Branco
America/Rosario=America/Argentina/Cordoba
America/Santa_Isabel=America/Tijuana
America/Santarem
America/Santiago
America/Santo_Domingo
America/Sao_Paulo
America/Scoresbysund
America/Shiprock=America/Denver
America/Sitka
America/St_Barthelemy
America/St_Johns
America/St_Kitts
America/St_Lucia
America/St_Thomas
America/St_Vincent
America/Swift_Current
America/Tegucigalpa
America/Thule
America/Thunder_Bay=America/Toronto
America/Tijuana
America/Toronto
America/Tortola
America/Vancouver
America/Virgin=America/St_Thomas
America/Whitehorse
America/Winnipeg
America/Yakutat
America/Yellowknife=America/Edmonton
Antarctica/Casey
Antarctica/Davis
Antarctica/DumontDUrville
Antarctica/Macquarie
Antarctica/Mawson
Antarctica/McMurdo
Antarctica/Palmer
Antarctica/Rothera
Antarctica/South_Pole=Antarctica/McMurdo
Antarctica/Syowa
Antarctica/Troll
Antarctica/Vostok
Arctic/Longyearbyen
Asia/Aden
Asia/Almaty
Asia/Amman
Asia/Anadyr
Asia/Aqtau
Asia/Aqtobe
Asia/Ashgabat
Asia/Ashkhabad=Asia/Ashgabat
Asia/Atyrau
Asia/Baghdad
Asia/Bahrain
Asia/Baku
Asia/Bangkok
Asia/Barnaul
Asia/Beirut
Asia/Bishkek
Asia/Brunei
Asia/Calcutta=Asia/Kolkata
Asia/Chita
Asia/Choibalsan=Asia/Ulaanbaatar
Asia/Chongqing=Asia/Shanghai
Asia/Chungking=Asia/Shanghai
Asia/Colombo
Asia/Dacca=Asia/Dhaka
Asia/Damascus
Asia/Dhaka
Asia/Dili
Asia/Dubai
Asia/Dushanbe
Asia/Famagusta
Asia/Gaza
Asia/Harbin=Asia/Shanghai
Asia/Hebron
Asia/Ho_Chi_Minh
Asia/Hong_Kong
Asia/Hovd
Asia/Irkutsk
Asia/Istanbul=Europe/Istanbul
Asia/Jakarta
Asia/Jayapura
Asia/Jerusalem
Asia/Kabul
Asia/Kamchatka
Asia/Karachi
Asia/Kashgar=Asia/Urumqi
Asia/Kathmandu
Asia/Katmandu=Asia/Kathmandu
Asia/Khandyga
Asia/Kolkata
Asia/Krasnoyarsk
Asia/Kuala_Lumpur
Asia/Kuching
Asia/Kuwait
Asia/Macao=Asia/Macau
Asia/Macau
Asia/Magadan
Asia/Makassar
Asia/Manila
Asia/Muscat
Asia/Nicosia
Asia/Novokuznetsk
Asia/Novosibirsk
Asia/Omsk
Asia/Oral
Asia/Phnom_Penh
Asia/Pontianak
Asia/Pyongyang
Asia/Qatar
Asia/Qostanay
Asia/Qyzylorda
Asia/Rangoon=Asia/Yangon
Asia/Riyadh
Asia/Saigon=Asia/Ho_Chi_Minh
Asia/Sakhalin
Asia/Samarkand
Asia/Seoul
Asia/Shanghai
Asia/Singapore
Asia/Srednekolymsk
Asia/Taipei
Asia/Tashkent
Asia/Tbilisi
Asia/Tehran
Asia/Tel_Aviv=Asia/Jerusalem
Asia/Thimbu=Asia/Thimphu
Asia/Thimphu
Asia/Tokyo
Asia/Tomsk
Asia/Ujung_Pandang=Asia/Makassar
Asia/Ulaanbaatar
Asia/Ulan_Bator=Asia/Ulaanbaatar
Asia/Urumqi
Asia/Ust-Nera
Asia/Vientiane
Asia/Vladivostok
Asia/Yakutsk
Asia/Yangon
Asia/Yekaterinburg
Asia/Yerevan
Atlantic/Azores
Atlantic/Bermuda
Atlantic/Canary
Atlantic/Cape_Verde
Atlantic/Faeroe=Atlantic/Faroe
Atlantic/Faroe
Atlantic/Jan_Mayen=Arctic/Longyearbyen
Atlantic/Madeira
Atlantic/Reykjavik
Atlantic/South_Georgia
Atlantic/St_Helena
Atlantic/Stanley
Australia/ACT=Australia/Sydney
Australia/Adelaide
Australia/Brisbane
Australia/Broken_Hill
Australia/Canberra=Australia/Sydney
Australia/Currie=Australia/Hobart
Australia/Darwin
Australia/Eucla
Australia/Hobart
Australia/LHI=Australia/Lord_Howe
Australia/Lindeman
Australia/Lord_Howe
Australia/Melbourne
Australia/NSW=Australia/Sydney
Australia/North=Australia/Darwin
Australia/Perth
Australia/Queensland=Australia/Brisbane
Australia/South=Australia/Adelaide
Australia/Sydney
Australia/Tasmania=Australia/Hobart
Australia/Victoria=Australia/Melbourne
Australia/West=Australia/Perth
Australia/Yancowinna=Australia/Broken_Hill
Brazil/Acre=America/Rio_Branco
Brazil/DeNoronha=America/Noronha
Brazil/East=America/Sao_Paulo
Brazil/West=America/Manaus
CET
CST6CDT
Canada/Atlantic=America/Halifax
Canada/Central=America/Winnipeg
Canada/Eastern=America/Toronto
Canada/Mountain=America/Edmonton
Canada/Newfoundland=America/St_Johns
Canada/Pacific=America/Vancouver
Canada/Saskatchewan=America/Regina
Canada/Yukon=America/Whitehorse
Chile/Continental=America/Santiago
Chile/EasterIsland=Pacific/Easter
Cuba
EET
EST
EST5EDT
Egypt
Eire
Etc/GMT=UTC
Etc/GMT+0=UTC
Etc/GMT+1
Etc/GMT+10
Etc/GMT+11
Etc/GMT+12
Etc/GMT+2
Etc/GMT+3
Etc/GMT+4
Etc/GMT+5
Etc/GMT+6
Etc/GMT+7
Etc/GMT+8
Etc/GMT+9
Etc/GMT-0=UTC
Etc/GMT-1
Etc/GMT-10
Etc/GMT-11
Etc/GMT-12
Etc/GMT-13
Etc/GMT-14
Etc/GMT-2
Etc/GMT-3
Etc/GMT-4
Etc/GMT-5
Etc/GMT-6
Etc/GMT-7
Etc/GMT-8
Etc/GMT-9
Etc/GMT0=UTC
Etc/Greenwich=UTC
Etc/UCT=UTC
Etc/UTC=UTC
Etc/Universal=UTC
Etc/Zulu=UTC
Europe/Amsterdam
Europe/Andorra
Europe/Astrakhan
Europe/Athens
Europe/Belfast=Europe/London
Europe/Belgrade
Europe/Berlin
Europe/Bratislava
Europe/Brussels
Europe/Bucharest
Europe/Budapest
Europe/Busingen
Europe/Chisinau
Europe/Copenhagen
Europe/Dublin
Europe/Gibraltar
Europe/Guernsey
Europe/Helsinki
Europe/Isle_of_Man
Europe/Istanbul
Europe/Jersey
Europe/Kaliningrad
Europe/Kiev=Europe/Kyiv
Europe/Kirov
Europe/Kyiv
Europe/Lisbon
Europe/Ljubljana
Europe/London
Europe/Luxembourg
Europe/Madrid
Europe/Malta
Europe/Mariehamn
Europe/Minsk
Europe/Monaco
Europe/Moscow
Europe/Nicosia=Asia/Nicosia
Europe/Oslo
Europe/Paris
Europe/Podgorica
Europe/Prague
Europe/Riga
Europe/Rome
Europe/Samara
Europe/San_Marino
Europe/Sarajevo
Europe/Saratov
Europe/Simferopol
Europe/Skopje
Europe/Sofia
Europe/Stockholm
Europe/Tallinn
Europe/Tirane
Europe/Tiraspol=Europe/Chisinau
Europe/Ulyanovsk
Europe/Uzhgorod=Europe/Kyiv
Europe/Vaduz
Europe/Vatican
Europe/Vienna
Europe/Vilnius
Europe/Volgograd
Europe/Warsaw
Europe/Zagreb
Europe/Zaporozhye=Europe/Kyiv
Europe/Zurich
GB
GB-Eire
GMT=UTC
GMT+0
GMT-0
GMT0
Greenwich
HST
Hongkong
Iceland
Indian/Antananarivo
Indian/Chagos
Indian/Christmas
Indian/Cocos
Indian/Comoro
Indian/Kerguelen
Indian/Mahe
Indian/Maldives
Indian/Mauritius
Indian/Mayotte
Indian/Reunion
Iran
Israel
Jamaica
Japan
Kwajalein
Libya
MET
MST
MST7MDT
Mexico/BajaNorte=America/Tijuana
Mexico/BajaSur=America/Mazatlan
Mexico/General=America/Mexico_City
NZ
NZ-CHAT
Navajo
PRC
PST8PDT
Pacific/Apia
Pacific/Auckland
Pacific/Bougainville
Pacific/Chatham
Pacific/Chuuk
Pacific/Easter
Pacific/Efate
Pacific/Enderbury=Pacific/Kanton
Pacific/Fakaofo
Pacific/Fiji
Pacific/Funafuti
Pacific/Galapagos
Pacific/Gambier
Pacific/Guadalcanal
Pacific/Guam
Pacific/Honolulu
Pacific/Johnston=Pacific/Honolulu
Pacific/Kanton
Pacific/Kiritimati
Pacific/Kosrae
Pacific/Kwajalein
Pacific/Majuro
Pacific/Marquesas
Pacific/Midway
Pacific/Nauru
Pacific/Niue
Pacific/Norfolk
Pacific/Noumea
Pacific/Pago_Pago
Pacific/Palau
Pacific/Pitcairn
Pacific/Pohnpei
Pacific/Ponape=Pacific/Pohnpei
Pacific/Port_Moresby
Pacific/Rarotonga
Pacific/Saipan
Pacific/Samoa=Pacific/Pago_Pago
Pacific/Tahiti
Pacific/Tarawa
Pacific/Tongatapu
Pacific/Truk=Pacific/Chuuk
Pacific/Wake
Pacific/Wallis
Pacific/Yap=Pacific/Chuuk
Poland
Portugal
ROC
ROK
Singapore
Turkey
UCT
US/Alaska=America/Anchorage
US/Aleutian=America/Adak
US/Arizona=America/Phoenix
US/Central=America/Chicago
US/East-Indiana=America/Indiana/Indianapolis
US/Eastern=America/New_York
US/Hawaii=Pacific/Honolulu
US/Indiana-Starke=America/Indiana/Knox
US/Michigan=America/Detroit
US/Mountain=America/Denver
US/Pacific=America/Los_Angeles
US/Samoa=Pacific/Pago_Pago
UTC
Universal
W-SU
WET
Zulu`
